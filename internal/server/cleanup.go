package server

import (
	"fmt"
	"io/fs"
	"os"
	"strings"
)

func sweepUploads(dir *os.Root) error {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			child, err := openBrowseDir(dir, name)
			if err != nil {
				return fmt.Errorf("open directory %q: %w", name, err)
			}
			err = sweepUploads(child)
			child.Close()
			if err != nil {
				return fmt.Errorf("sweep directory %q: %w", name, err)
			}
		} else if entry.Type().IsRegular() && strings.HasPrefix(name, uploadPrefix) {
			info, err := dir.Lstat(name)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if info.Mode().IsRegular() {
				if err := dir.Remove(name); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
		}
	}
	return nil
}
