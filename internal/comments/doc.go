// Package comments hides and restores declaration documentation in a Go module.
//
// Comments are keyed by import path, package name, and declaration rather than
// by filename. Consequently, a comment can follow a method moved between files
// in the same package.
//
// A module-level lock serializes commands that share the same backup. Hide
// saves the original comments before replacing source files. Restore retains
// entries until the source writes succeed, so an interrupted command can be
// retried.
package comments
