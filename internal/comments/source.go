package comments

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type identity struct {
	Package     string `json:"package"`
	PackageName string `json:"package_name"`
	Declaration string `json:"declaration"`
}

type declaration struct {
	file      *sourceFile
	line      int
	docStart  int
	doc       string
	hasDoc    bool
	editable  bool
	protected bool
}

type sourceFile struct {
	path  string
	data  []byte
	edits []edit
}

type edit struct {
	start, end int
	text       string
}

var moduleLine = regexp.MustCompile(`(?m)^\s*module[ \t]+("[^"\r\n]*"|[^ \t\r\n]+)`)
var directive = regexp.MustCompile(`(?m)^[ \t*]*(?:[a-z][a-z0-9_-]*:[a-z0-9_-]+|nolint\b|noinspection\b|line[ \t]+|extern[ \t]+|export[ \t]+|[+]build[ \t]+|[+]k8s:|#cgo\b)`)

func scan(root string) (map[identity][]declaration, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, fmt.Errorf("read go.mod from module root: %w", err)
	}
	match := moduleLine.FindSubmatch(data)
	if match == nil {
		return nil, fmt.Errorf("go.mod has no module path")
	}
	module := string(match[1])
	if strings.HasPrefix(module, "\"") {
		module, err = strconv.Unquote(module)
		if err != nil {
			return nil, fmt.Errorf("read module path: %w", err)
		}
	}

	index := make(map[identity][]declaration)
	err = filepath.WalkDir(root, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if name == root {
				return nil
			}
			base := entry.Name()
			if base == "vendor" || base == "testdata" || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(name, "go.mod")); err == nil {
				return filepath.SkipDir
			} else if !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") ||
			strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "_") {
			return nil
		}
		dir, err := filepath.Rel(root, filepath.Dir(name))
		if err != nil {
			return err
		}
		return scanFile(name, path.Join(module, filepath.ToSlash(dir)), index)
	})
	return index, err
}

func scanFile(name, pkg string, index map[identity][]declaration) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, name, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	offset := positions.File(file.Pos()).Offset
	source := &sourceFile{path: name, data: data}
	generated := ast.IsGenerated(file)

	for _, node := range file.Decls {
		symbol, doc := declarationName(node)
		if symbol == "" {
			continue
		}
		start := offset(node.Pos())
		line := lineStart(data, start)
		decl := declaration{
			file: source, line: line, hasDoc: doc != nil,
			editable: !generated && len(bytes.TrimSpace(data[line:start])) == 0,
		}
		if doc != nil {
			start := offset(doc.Pos())
			decl.docStart = lineStart(data, start)
			if decl.docStart >= line || len(bytes.TrimSpace(data[decl.docStart:start])) != 0 {
				decl.editable = false
			} else {
				decl.doc = string(data[decl.docStart:line])
			}
			decl.protected = protectedDoc(doc)
		}
		key := identity{Package: pkg, PackageName: file.Name.Name, Declaration: symbol}
		index[key] = append(index[key], decl)
	}
	return nil
}

func lineStart(data []byte, offset int) int {
	return bytes.LastIndexByte(data[:offset], '\n') + 1
}

func declarationName(node ast.Decl) (string, *ast.CommentGroup) {
	switch node := node.(type) {
	case *ast.FuncDecl:
		if node.Recv == nil {
			return node.Name.Name, node.Doc
		}
		if len(node.Recv.List) != 1 {
			return "", nil
		}
		receiver := receiverName(node.Recv.List[0].Type)
		if receiver != "" {
			return "(" + receiver + ")." + node.Name.Name, node.Doc
		}
	case *ast.GenDecl:
		if node.Tok == token.TYPE && !node.Lparen.IsValid() && len(node.Specs) == 1 {
			return node.Specs[0].(*ast.TypeSpec).Name.Name, node.Doc
		}
	}
	return "", nil
}

func receiverName(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.StarExpr:
		if name := receiverName(expr.X); name != "" {
			return "*" + name
		}
	case *ast.IndexExpr:
		return receiverName(expr.X)
	case *ast.IndexListExpr:
		return receiverName(expr.X)
	case *ast.ParenExpr:
		return receiverName(expr.X)
	}
	return ""
}

func protectedDoc(doc *ast.CommentGroup) bool {
	for _, comment := range doc.List {
		body := comment.Text[2:]
		if directive.MatchString(body) {
			return true
		}
		body = strings.ToLower(body)
		if strings.Contains(body, "copyright") || strings.Contains(body, "spdx-license-identifier") ||
			strings.Contains(body, "licensed under") || strings.Contains(body, "all rights reserved") ||
			strings.Contains(body, "permission is hereby granted") {
			return true
		}
	}
	return false
}

func (file *sourceFile) write() error {
	slices.SortFunc(file.edits, func(a, b edit) int { return a.start - b.start })
	var result bytes.Buffer
	offset := 0
	for _, edit := range file.edits {
		result.Write(file.data[offset:edit.start])
		result.WriteString(edit.text)
		offset = edit.end
	}
	result.Write(file.data[offset:])

	current, err := os.ReadFile(file.path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, file.data) {
		return fmt.Errorf("%s changed during the scan", file.path)
	}
	info, err := os.Stat(file.path)
	if err != nil {
		return err
	}
	return writeAtomic(file.path, result.Bytes(), info.Mode().Perm())
}

// validDoc verifies that saved text consists of an attached documentation group.
func validDoc(text string) bool {
	const header = "package p\n"
	if !strings.HasSuffix(text, "\n") {
		return false
	}
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, "", header+text+"func f() {}\n", parser.ParseComments|parser.SkipObjectResolution)
	if err != nil || len(file.Decls) != 1 || len(file.Comments) != 1 {
		return false
	}
	decl, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok || decl.Name.Name != "f" || decl.Doc != file.Comments[0] {
		return false
	}
	offset := positions.File(file.Pos()).Offset
	return offset(decl.Pos()) == len(header)+len(text) &&
		strings.TrimSpace(text[:offset(decl.Doc.Pos())-len(header)]) == ""
}
