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

var moduleLine = regexp.MustCompile(`(?m)^\s*module[ \t]+("[^"\r\n]*"|[^ \t\r\n]+)`)
var directive = regexp.MustCompile(`(?m)^[ \t*]*(?:[a-z][a-z0-9_-]*:[a-z0-9_-]+|nolint\b|noinspection\b|line[ \t]+|extern[ \t]+|export[ \t]+|[+]build[ \t]+|[+]k8s:|#cgo\b)`)

func modulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("read go.mod from module root: %w", err)
	}
	match := moduleLine.FindSubmatch(data)
	if match == nil {
		return "", fmt.Errorf("go.mod has no module path")
	}
	module := string(match[1])
	if strings.HasPrefix(module, "\"") {
		module, err = strconv.Unquote(module)
		if err != nil {
			return "", fmt.Errorf("read module path: %w", err)
		}
	}

	return module, nil
}

func scan(root, module string, selected scope, workers int, include func(string) bool) (map[identity][]declaration, error) {
	type input struct{ name, pkg string }
	var inputs []input
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			dir, err := filepath.Rel(root, name)
			if err != nil {
				return err
			}
			dir = filepath.ToSlash(dir)
			if !selected.includes(dir) && !within(selected.dir, dir) {
				return filepath.SkipDir
			}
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
		dir = filepath.ToSlash(dir)
		if !selected.includes(dir) || !include(dir) {
			return nil
		}
		inputs = append(inputs, input{name, path.Join(module, dir)})
		return nil
	})
	if err != nil {
		return nil, err
	}

	indexes := make([]map[identity][]declaration, min(workers, len(inputs)))
	for i := range indexes {
		indexes[i] = make(map[identity][]declaration)
	}
	failures := make([]error, len(inputs))
	parallel(len(inputs), workers, func(worker, i int) {
		file := inputs[i]
		failures[i] = scanFile(file.name, file.pkg, indexes[worker])
	})
	for _, err := range failures {
		if err != nil {
			return nil, err
		}
	}

	if len(indexes) == 0 {
		return nil, nil
	}
	index := indexes[0]
	for _, local := range indexes[1:] {
		for key, decls := range local {
			if previous := index[key]; len(previous) != 0 {
				decls = append(previous, decls...)
			}
			index[key] = decls
		}
	}
	return index, nil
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
