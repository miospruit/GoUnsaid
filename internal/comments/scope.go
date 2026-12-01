package comments

import (
	"fmt"
	"path/filepath"
	"strings"
)

type scope struct {
	dir       string
	recursive bool
}

func parseScope(dir string) (scope, error) {
	if dir == "" {
		return scope{recursive: true}, nil
	}
	if filepath.IsAbs(dir) {
		return scope{}, fmt.Errorf("directory must be relative to the module root: %q", dir)
	}
	dir = filepath.ToSlash(dir)
	recursive := dir == "..." || strings.HasSuffix(dir, "/...")
	if recursive {
		dir = strings.TrimSuffix(strings.TrimSuffix(dir, "..."), "/")
		if dir == "" {
			dir = "."
		}
	}
	dir = filepath.Clean(filepath.FromSlash(dir))
	if !filepath.IsLocal(dir) {
		return scope{}, fmt.Errorf("directory must be relative to the module root: %q", dir)
	}
	return scope{dir: filepath.ToSlash(dir), recursive: recursive}, nil
}

func within(dir, parent string) bool {
	return parent == "." || dir == parent || strings.HasPrefix(dir, parent+"/")
}

func (s scope) includes(dir string) bool {
	return s.dir == "" || dir == s.dir || (s.recursive && within(dir, s.dir))
}

func packageDir(module, pkg string) (string, bool) {
	if pkg == module {
		return ".", true
	}
	return strings.CutPrefix(pkg, module+"/")
}
