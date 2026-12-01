# Go comment toggle

`comments` temporarily moves Go documentation comments into a local JSON
backup and restores them above their declarations.

## Install and run

Install or update the command from this checkout:

```sh
go install ./cmd/comments
```

With the Go binary directory on your PATH, run from the target module's root,
where its `go.mod` lives.

| Command | Effect |
| --- | --- |
| `comments hide` | Save and hide eligible documentation comments. |
| `comments restore` | Restore eligible saved comments. |
| `comments toggle` | Restore if the selected scope has saved comments. Otherwise hide. |

To work on a single package, pass its directory. Append `/...` to include
subdirectories, for example when a service contains multiple packages.

```sh
comments toggle --dir internal/storage
comments hide --dir services/billing/...
comments restore --dir services/billing/...
```

Each scope determines its toggle state from its own entries in the module's
shared backup. Paths are relative to the module root, and `--dir .` selects
only the root package.

## Configure visibility and parallelism

Put `.go-comments.yml` alongside `go.mod`. Both settings are optional.

```yaml
workers: 24
rules:
  - directory: '^api(/|$)'
    global: always-show
  - directory: '^internal/legacy(/|$)'
    global: never-show
```

Rules use Go regular expressions against module-relative directory paths with
forward slashes. The root directory is `.`. The first matching rule wins.

Global commands enforce the rules in either direction. They restore saved
comments in `always-show` directories and hide eligible comments in
`never-show` directories. Only entries from unruled directories determine
the direction of a global toggle. An explicit `--dir` overrides visibility
rules for that invocation.

The worker limit applies to source parsing, backup comment validation, and source
writes, including when you use `--dir`. The default is 8. Values from 1 to 256
are accepted. Set it to 1 to run those stages serially.

## Backup and recovery

The CLI saves documentation for functions, methods, and standalone type
declarations in `.go-comments.json` before writing source files. It leaves
function-body comments, license headers, generated files, and comment groups
with recognized tool directives in place. Nested modules, vendored code, and
test fixture directories are skipped.

A saved comment is keyed by package import path, package name, and declaration.
For example, the comment on `(*Store).Save` follows that method from
`write.go` to `save.go` within the same package.

If you delete or rename a declaration, move it to another package, or give it
different documentation while its comment is hidden, the CLI restores the other
matches and reports the unresolved entry with exit status 1. Ambiguous matches
are also reported. Those entries stay in the backup, so a toggle for that scope
will keep attempting to restore. If a declaration was intentionally removed,
you can remove its entry from the JSON array after saving any text you want to
keep.

After the final entry is restored, the CLI removes the backup. If a write
fails, keep the backup and retry the command. If the process was forcibly stopped
and left a `.go-comments.json.lock` directory, remove that empty directory
only after confirming that no `comments` process is running.

## Try it on a small Go module

Run this from the checkout. It builds the CLI and creates a separate module in a
temporary directory. The output shows the method before hiding its comment,
after hiding it, and after moving it to another file and restoring the comment.

```sh
(
  set -eu
  demo=$(mktemp -d)
  go build -o "$demo/comments" ./cmd/comments
  cd "$demo"
  go mod init example.com/storage

  cat > store.go <<'GO'
package storage

type Store struct{}
GO

  cat > write.go <<'GO'
package storage

// Save stores a value.
func (*Store) Save() {}
GO

  printf '\nBefore (write.go)\n'
  cat write.go

  ./comments hide
  printf '\nAfter hide (write.go)\n'
  cat write.go
  printf '\nBackup (.go-comments.json)\n'
  cat .go-comments.json

  mv write.go save.go
  ./comments restore
  printf '\nAfter restore (save.go)\n'
  cat save.go

  printf '\nDemo files: %s\n' "$demo"
)
```

## Develop and benchmark

[cmd/comments](cmd/comments) contains the CLI entry point and flag handling.
[internal/comments](internal/comments) contains the implementation and its tests.
Within that package, `comments.go` coordinates commands, `source.go` discovers
declarations, `edit.go` applies file edits, and `backup.go` handles saved
comments. `config.go` and `scope.go` handle YAML and directory selection.

```sh
go test ./...
go test -race ./...
go vet ./...
```

The benchmarks measure hide and restore separately, including scanning,
backup handling, and source writes. Fixture creation and resets are excluded.
`BenchmarkModule` varies the module size and includes a single-package case.
`BenchmarkWorkers` compares 1, 8, 24, and 48 workers on the same 1,000-file
fixture.

```sh
go test ./internal/comments -run '^$' -bench '^BenchmarkModule$' -benchmem -benchtime=3x
go test ./internal/comments -run '^$' -bench '^BenchmarkWorkers$' -benchmem -benchtime=1x
```

In a separate CLI run on an Apple M2 Pro, 10,000 files with 200,000 comments took
27.6 seconds to hide and 27.1 seconds to restore with 24 workers. The backup was
39.5 MB. Results depend on the files and storage. Selecting a package or service
limits how much source the CLI scans and rewrites.
