// Package comments hides and restores documentation comments in a Go module.
package comments

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

const backupName = ".go-comments.json"

type savedComment struct {
	identity
	Text string `json:"text"`
}

// Run executes hide or restore in root and sends unresolved entries to diagnostics.
func Run(root, command string, diagnostics io.Writer) (err error) {
	root = filepath.Clean(root)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return fmt.Errorf("run from the Go module root: %w", err)
	}
	lock := filepath.Join(root, backupName+".lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		return fmt.Errorf("acquire %s: %w", lock, err)
	}
	defer func() { err = errors.Join(err, os.Remove(lock)) }()

	backup := filepath.Join(root, backupName)
	saved, err := readBackup(backup)
	if err != nil {
		return err
	}
	if command == "restore" && len(saved) == 0 {
		return nil
	}
	index, err := scan(root)
	if err != nil {
		return err
	}
	switch command {
	case "hide":
		return hide(backup, saved, index, diagnostics)
	case "restore":
		return restore(backup, saved, index, diagnostics)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func hide(backup string, saved []savedComment, index map[identity][]declaration, diagnostics io.Writer) error {
	previous := make(map[identity]string, len(saved))
	for _, entry := range saved {
		previous[entry.identity] = entry.Text
	}

	var files []*sourceFile
	unresolved := 0
	originalCount := len(saved)
	for _, key := range sortedKeys(index) {
		matches := index[key]
		for _, decl := range matches {
			if !decl.hasDoc || !decl.editable || decl.protected {
				continue
			}
			if len(matches) != 1 {
				report(diagnostics, key, "multiple matching declarations")
				unresolved++
				break
			}
			if old, exists := previous[key]; exists {
				if old != decl.doc {
					report(diagnostics, key, "documentation differs from saved comment")
					unresolved++
					break
				}
			} else {
				saved = append(saved, savedComment{identity: key, Text: decl.doc})
			}
			files = queue(files, decl.file, edit{start: decl.docStart, end: decl.line})
		}
	}
	if len(saved) != originalCount {
		if err := writeBackup(backup, saved); err != nil {
			return err
		}
	}
	return errors.Join(writeFiles(files), unresolvedError(unresolved))
}

func restore(backup string, saved []savedComment, index map[identity][]declaration, diagnostics io.Writer) error {
	var files []*sourceFile
	var remaining []savedComment
	for _, entry := range saved {
		matches := index[entry.identity]
		switch {
		case len(matches) == 0:
			report(diagnostics, entry.identity, "declaration not found")
		case len(matches) > 1:
			report(diagnostics, entry.identity, "multiple matching declarations")
		default:
			decl := matches[0]
			switch {
			case decl.doc == entry.Text:
				continue
			case decl.hasDoc:
				report(diagnostics, entry.identity, "declaration already has different documentation")
			case !decl.editable:
				report(diagnostics, entry.identity, "declaration cannot be edited on its own line")
			default:
				files = queue(files, decl.file, edit{start: decl.line, end: decl.line, text: entry.Text})
				continue
			}
		}
		remaining = append(remaining, entry)
	}
	if err := writeFiles(files); err != nil {
		return err
	}
	if len(remaining) == 0 {
		return os.Remove(backup)
	}
	if len(remaining) != len(saved) {
		if err := writeBackup(backup, remaining); err != nil {
			return err
		}
	}
	return unresolvedError(len(remaining))
}

func sortedKeys(index map[identity][]declaration) []identity {
	keys := make([]identity, 0, len(index))
	for key := range index {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b identity) int {
		for _, pair := range [][2]string{{a.Package, b.Package}, {a.PackageName, b.PackageName}, {a.Declaration, b.Declaration}} {
			if pair[0] < pair[1] {
				return -1
			}
			if pair[0] > pair[1] {
				return 1
			}
		}
		return 0
	})
	return keys
}

func queue(files []*sourceFile, file *sourceFile, change edit) []*sourceFile {
	if len(file.edits) == 0 {
		files = append(files, file)
	}
	file.edits = append(file.edits, change)
	return files
}

func writeFiles(files []*sourceFile) error {
	for _, file := range files {
		if err := file.write(); err != nil {
			return fmt.Errorf("write %s: %w", file.path, err)
		}
	}
	return nil
}

func report(out io.Writer, key identity, reason string) {
	fmt.Fprintf(out, "%s (%s) %s: %s\n", key.Package, key.PackageName, key.Declaration, reason)
}

func unresolvedError(count int) error {
	if count == 0 {
		return nil
	}
	return fmt.Errorf("%d unresolved declaration(s); see diagnostics and %s", count, backupName)
}

func readBackup(name string) ([]savedComment, error) {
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
			!validDoc(entry.Text) || seen[entry.identity] {
			return nil, fmt.Errorf("%s has an invalid or duplicate entry for %v", name, entry.identity)
		}
		seen[entry.identity] = true
	}
	return saved, nil
}

func writeBackup(name string, saved []savedComment) error {
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(name, append(data, '\n'), 0600)
}

func writeAtomic(name string, data []byte, mode fs.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(name), ".comments-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())

	_, writeErr := temp.Write(data)
	modeErr := temp.Chmod(mode)
	syncErr := temp.Sync()
	if err := errors.Join(writeErr, modeErr, syncErr, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), name)
}
