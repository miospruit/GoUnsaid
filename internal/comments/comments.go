package comments

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// Run executes hide, restore, or toggle in root and sends unresolved entries to diagnostics.
func Run(root, command, dir string, diagnostics io.Writer) (err error) {
	root = filepath.Clean(root)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return fmt.Errorf("run from the Go module root: %w", err)
	}
	lock := filepath.Join(root, backupName+".lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		return fmt.Errorf("acquire %s: %w", lock, err)
	}
	defer func() { err = errors.Join(err, os.Remove(lock)) }()

	selected, err := parseScope(dir)
	if err != nil {
		return err
	}
	module, err := modulePath(root)
	if err != nil {
		return err
	}
	cfg, err := readConfig(root, dir == "")
	if err != nil {
		return err
	}
	backup := filepath.Join(root, backupName)
	saved, err := readBackup(backup, cfg.Workers)
	if err != nil {
		return err
	}

	inScope := func(key identity) bool {
		dir, belongs := packageDir(module, key.Package)
		return selected.dir == "" || (belongs && selected.includes(dir))
	}
	policy := func(key identity) visibility {
		dir, belongs := packageDir(module, key.Package)
		if !belongs {
			return ""
		}
		return cfg.visibility(dir)
	}
	if command == "toggle" {
		command = "hide"
		for _, entry := range saved {
			if inScope(entry.identity) && policy(entry.identity) == "" {
				command = "restore"
				break
			}
		}
	}
	if command != "hide" && command != "restore" {
		return fmt.Errorf("unknown command %q", command)
	}
	action := func(dir string) string {
		switch cfg.visibility(dir) {
		case alwaysShow:
			return "restore"
		case neverShow:
			return "hide"
		default:
			return command
		}
	}
	restoreSelected := func(key identity) bool {
		if !inScope(key) {
			return false
		}
		dir, belongs := packageDir(module, key.Package)
		if !belongs {
			return command == "restore"
		}
		return action(dir) == "restore"
	}
	restoreNeeded := slices.ContainsFunc(saved, func(entry savedComment) bool {
		return restoreSelected(entry.identity)
	})
	if command == "restore" && !restoreNeeded && len(cfg.Rules) == 0 {
		return nil
	}
	index, err := scan(root, module, selected, cfg.Workers, func(dir string) bool {
		return restoreNeeded || action(dir) == "hide"
	})
	if err != nil {
		return err
	}
	var toHide map[identity][]declaration
	if !restoreNeeded {
		toHide = index
	} else if len(cfg.Rules) != 0 {
		toHide = make(map[identity][]declaration)
		for key, decls := range index {
			dir, _ := packageDir(module, key.Package)
			if action(dir) == "hide" {
				toHide[key] = decls
				delete(index, key)
			}
		}
	}
	if len(toHide) != 0 {
		saved, err = hide(backup, saved, toHide, cfg.Workers, diagnostics)
		if err != nil {
			return err
		}
	}
	if restoreNeeded {
		return restore(backup, saved, index, restoreSelected, cfg.Workers, diagnostics)
	}
	return nil
}

func hide(backup string, saved []savedComment, index map[identity][]declaration, workers int, diagnostics io.Writer) ([]savedComment, error) {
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
			return nil, err
		}
	}
	return saved, errors.Join(writeFiles(files, workers), unresolvedError(unresolved))
}

func restore(backup string, saved []savedComment, index map[identity][]declaration, selected func(identity) bool, workers int, diagnostics io.Writer) error {
	var files []*sourceFile
	var remaining []savedComment
	unresolved := 0
	for _, entry := range saved {
		if !selected(entry.identity) {
			remaining = append(remaining, entry)
			continue
		}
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
		unresolved++
	}
	if err := writeFiles(files, workers); err != nil {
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
	return unresolvedError(unresolved)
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

func report(out io.Writer, key identity, reason string) {
	fmt.Fprintf(out, "%s (%s) %s: %s\n", key.Package, key.PackageName, key.Declaration, reason)
}

func unresolvedError(count int) error {
	if count == 0 {
		return nil
	}
	return fmt.Errorf("%d unresolved declaration(s); see diagnostics and %s", count, backupName)
}
