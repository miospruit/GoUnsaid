package comments

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

type sourceFile struct {
	path  string
	data  []byte
	edits []edit
}

type edit struct {
	start, end int
	text       string
}

func queue(files []*sourceFile, file *sourceFile, change edit) []*sourceFile {
	if len(file.edits) == 0 {
		files = append(files, file)
	}
	file.edits = append(file.edits, change)
	return files
}

func writeFiles(files []*sourceFile, workers int) error {
	// Each job replaces a different file. Wait for every replacement before
	// restore can remove any entries from the backup.
	failures := make([]error, len(files))
	parallel(len(files), workers, func(_, i int) {
		if err := files[i].write(); err != nil {
			failures[i] = fmt.Errorf("write %s: %w", files[i].path, err)
		}
	})
	return errors.Join(failures...)
}

func (file *sourceFile) write() error {
	slices.SortFunc(file.edits, func(a, b edit) int { return a.start - b.start })
	var result bytes.Buffer
	offset := 0
	for _, edit := range file.edits {
		result.Write(file.data[offset:edit.start])
		result.WriteString(edit.text)
		offset = edit.end
	}
	result.Write(file.data[offset:])

	current, err := os.ReadFile(file.path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, file.data) {
		return fmt.Errorf("%s changed during the scan", file.path)
	}
	info, err := os.Stat(file.path)
	if err != nil {
		return err
	}
	return writeAtomic(file.path, result.Bytes(), info.Mode().Perm())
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
