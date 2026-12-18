package server

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishUpload(dir *os.Root, temp, target string) error {
	parent, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	fd := int(parent.Fd())
	return unix.Renameat2(fd, temp, fd, target, unix.RENAME_NOREPLACE)
}
