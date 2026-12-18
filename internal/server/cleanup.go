package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/pkg/sftp"
)

func sweepUploads(dir *os.Root) error {
	return sweepUploadDir(dir, false)
}

func sweepUploadDir(dir *os.Root, skipUnreadable bool) error {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		if skipUnreadable && errors.Is(err, fs.ErrPermission) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			child, err := openBrowseDir(dir, name)
			if errors.Is(err, sftp.ErrSSHFxPermissionDenied) {
				continue
			}
			if err != nil {
				return fmt.Errorf("open directory %q: %w", name, err)
			}
			err = sweepUploadDir(child, true)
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
