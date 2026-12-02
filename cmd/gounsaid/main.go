package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/miospruit/GoUnsaid/internal/comments"
)

const usage = "Usage: gounsaid <hide|restore|toggle> [--dir path[/...]] (run from the Go module root)"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	if len(args) == 0 || (args[0] != "hide" && args[0] != "restore" && args[0] != "toggle") {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprintln(stderr, usage) }
	dir := flags.String("dir", "", "module-relative directory (append /... for subdirectories)")
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	if err := comments.Run(".", args[0], *dir, stderr); err != nil {
		fmt.Fprintln(stderr, "gounsaid:", err)
		return 1
	}
	return 0
}
