package main

import (
	"fmt"
	"io"
	"os"

	"gocomment-toggle/internal/comments"
)

const usage = "Usage: comments <hide|restore> (run from the Go module root)"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	if len(args) != 1 || (args[0] != "hide" && args[0] != "restore") {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err := comments.Run(".", args[0], stderr); err != nil {
		fmt.Fprintln(stderr, "comments:", err)
		return 1
	}
	return 0
}
