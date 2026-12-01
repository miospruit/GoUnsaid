package comments

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectoryAndGlobalVisibility(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/demo\n")
	write(".go-comments.yml", `rules:
  - directory: '^pinned$'
    global: always-show
  - directory: '^(pinned|quiet)$'
    global: never-show
`)
	const source = "package demo\n\n// Work does work.\nfunc Work() {}\n"
	dirs := []string{"api", "api/sub", "apiother", "pinned", "quiet"}
	for _, dir := range dirs {
		write(dir+"/work.go", source)
	}
	run := func(command, dir string) {
		t.Helper()
		if err := Run(root, command, dir, io.Discard); err != nil {
			t.Fatalf("%s %q: %v", command, dir, err)
		}
	}
	check := func(dir string, visible bool) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, dir, "work.go"))
		if err != nil || strings.Contains(string(data), "// Work") != visible {
			t.Fatalf("%s: want visible=%v, got %q (%v)", dir, visible, data, err)
		}
	}

	run("toggle", "api")
	check("api", false)
	check("api/sub", true)
	run("toggle", "apiother")
	check("apiother", false)
	run("restore", "api")
	check("api", true)
	check("apiother", false)

	run("hide", "api/...")
	check("api", false)
	check("api/sub", false)
	run("hide", "pinned")
	check("pinned", false)
	run("toggle", "")
	for _, dir := range dirs[:4] {
		check(dir, true)
	}
	check("quiet", false)

	// A never-show entry does not make the next global toggle restore.
	run("toggle", "")
	for _, dir := range dirs[:3] {
		check(dir, false)
	}
	check("pinned", true)
	check("quiet", false)

	run("hide", "pinned")
	run("hide", "")
	check("pinned", true)
	run("restore", "quiet")
	check("quiet", true)
	check("api", false)
}

func TestDirectorySkipsUnrelatedBrokenSource(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"target", "unrelated"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"go.mod":            "module example.com/demo\n",
		"target/work.go":    "package target\n\n// Work does work.\nfunc Work() {}\n",
		"unrelated/work.go": "this will not parse",
		".go-comments.yml":  "rules: [{directory: '[', global: always-show}]\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Run(root, "hide", "", io.Discard); err == nil || !strings.Contains(err.Error(), "directory regex") {
		t.Fatalf("expected a regex error, got %v", err)
	}
	if err := Run(root, "hide", "target", io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"../outside", "/..."} {
		if err := Run(root, "hide", dir, io.Discard); err == nil {
			t.Fatalf("expected invalid scope %q to produce an error", dir)
		}
	}
}

func TestWorkerConfigForScopedAndGlobalCommands(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".go-comments.yml")
	for _, input := range []struct {
		yaml string
		want int
	}{
		{"", defaultWorkers},
		{"workers: 1\n", 1},
		{"workers: 24\n", 24},
		{"workers: 0\n", 0},
		{"workers: 257\n", 0},
	} {
		if err := os.WriteFile(path, []byte(input.yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, global := range []bool{false, true} {
			config, err := readConfig(root, global)
			if input.want == 0 && err != nil {
				continue
			}
			if err != nil || config.Workers != input.want || input.want == 0 {
				t.Fatalf("config %q (global=%v): workers=%d, error=%v", input.yaml, global, config.Workers, err)
			}
		}
	}
}
