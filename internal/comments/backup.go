package comments

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"strings"
)

const backupName = ".go-comments.json"

type savedComment struct {
	identity
	Text string `json:"text"`
}

func readBackup(name string, workers int) ([]savedComment, error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var saved []savedComment
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	seen := make(map[identity]bool, len(saved))
	for _, entry := range saved {
		if entry.Package == "" || entry.PackageName == "" || entry.Declaration == "" ||
			seen[entry.identity] {
			return nil, fmt.Errorf("%s has an invalid or duplicate entry for %v", name, entry.identity)
		}
		seen[entry.identity] = true
	}
	valid := make([]bool, len(saved))
	parallel(len(saved), workers, func(_, i int) {
		valid[i] = validDoc(saved[i].Text)
	})
	for i, ok := range valid {
		if !ok {
			return nil, fmt.Errorf("%s has invalid documentation for %v", name, saved[i].identity)
		}
	}
	return saved, nil
}

func writeBackup(name string, saved []savedComment) error {
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(name, append(data, '\n'), 0o600)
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
