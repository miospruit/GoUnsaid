# Go comment toggle

`comments` temporarily hides Go documentation comments and restores them above
their declarations. It uses the Go standard library and has no external dependencies.

Install the command from this checkout:

```sh
go install ./cmd/comments
```

With the Go binary directory on your PATH, run the command from the root of the
module you want to edit:

```sh
comments hide
comments restore
```

`hide` saves documentation for functions, methods, and standalone type declarations
in `.go-comments.json` before editing the source files. It leaves function-body
comments, license headers, generated files, and comment groups with tool directives
in place. It skips nested modules, vendored code, and test fixture directories.

`restore` matches the package import path, package name, and declaration. A saved
`(*Store).Save` comment can follow that method from `store.go` to `save.go`
within the same package. Missing or ambiguous declarations and declarations with
different documentation are reported to stderr and retained in the backup for
manual resolution. The command exits with status 1 when entries remain unresolved.

Both commands can be retried after a write error. Keep `.go-comments.json` until
all comments have been restored. If the process was forcibly stopped and left
`.go-comments.json.lock` behind, remove that empty directory once you have
confirmed that no `comments` process is running.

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

Run `go test ./...` to check the same workflow automatically.
