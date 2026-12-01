package comments

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkModule(b *testing.B) {
	for _, files := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("%d_files", files), func(b *testing.B) {
			benchmarkOperations(b, files, "", 0)
		})
	}
	b.Run("1000_files_one_package", func(b *testing.B) {
		benchmarkOperations(b, 1000, "pkg0", 0)
	})
}

func BenchmarkWorkers(b *testing.B) {
	for _, workers := range []int{1, 8, 24, 48} {
		b.Run(fmt.Sprintf("%d_workers", workers), func(b *testing.B) {
			benchmarkOperations(b, 1000, "", workers)
		})
	}
}

func benchmarkOperations(b *testing.B, files int, dir string, workers int) {
	b.Helper()
	for _, operation := range []struct{ command, reset string }{
		{"hide", "restore"},
		{"restore", "hide"},
	} {
		b.Run(operation.command, func(b *testing.B) {
			root, sourceBytes := benchmarkModule(b, files)
			if workers != 0 {
				data := fmt.Appendf(nil, "workers: %d\n", workers)
				if err := os.WriteFile(filepath.Join(root, ".go-comments.yml"), data, 0o644); err != nil {
					b.Fatal(err)
				}
			}
			run := func(command string) {
				b.Helper()
				if err := Run(root, command, dir, io.Discard); err != nil {
					b.Fatal(err)
				}
			}
			if operation.command == "restore" {
				run("hide")
			}
			b.ReportAllocs()
			if dir == "" {
				b.SetBytes(sourceBytes)
			}
			for b.Loop() {
				run(operation.command)
				b.StopTimer()
				run(operation.reset)
				b.StartTimer()
			}
		})
	}
}

func benchmarkModule(b *testing.B, files int) (string, int64) {
	b.Helper()
	root := b.TempDir()
	write := func(name, text string) {
		b.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	write("go.mod", "module example.com/benchmark\n")
	var total int64
	for file := range files {
		dir := fmt.Sprintf("pkg%d", file/10)
		if file%10 == 0 {
			if err := os.Mkdir(filepath.Join(root, dir), 0o755); err != nil {
				b.Fatal(err)
			}
		}
		var source strings.Builder
		fmt.Fprintf(&source, "package %s\n\n", dir)
		for decl := range 20 {
			name := fmt.Sprintf("Process%d_%d", file, decl)
			fmt.Fprintf(&source, "// %s doubles the input and adjusts the result.\nfunc %s(value int) int {\n\tdoubled := value * 2\n\treturn doubled + 1\n}\n\n", name, name)
		}
		write(filepath.Join(dir, fmt.Sprintf("source%d.go", file)), source.String())
		total += int64(source.Len())
	}
	return root, total
}
