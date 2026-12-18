package server

import (
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/pkg/sftp"
)

type browseFS struct{ root *os.Root }

func (b browseFS) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	if r.Pflags() != (sftp.FileOpenFlags{Read: true}) {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	dir, name, err := b.openParent(r.Filepath)
	if err != nil {
		return nil, err
	}
	defer b.closeDir(dir)

	info, err := dir.Lstat(name)
	if err != nil {
		return nil, browseError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	file, err := dir.Open(name)
	if err != nil {
		return nil, browseError(err)
	}
	// Verify the open handle before reading, in case the entry changed after Lstat.
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		file.Close()
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	return readHandle{file}, nil
}

func (browseFS) Filecmd(*sftp.Request) error { return sftp.ErrSSHFxPermissionDenied }

func (b browseFS) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	switch r.Method {
	case "List", "Stat":
		return b.lookup(r.Filepath, r.Method)
	default:
		return nil, sftp.ErrSSHFxPermissionDenied
	}
}

func (b browseFS) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	return b.lookup(r.Filepath, "Lstat")
}

func (b browseFS) lookup(clientPath, method string) (sftp.ListerAt, error) {
	dir, name, err := b.openParent(clientPath)
	if err != nil {
		return nil, err
	}
	defer b.closeDir(dir)
	if method != "List" {
		info, err := dir.Lstat(name)
		if err != nil {
			return nil, browseError(err)
		}
		if method == "Stat" && info.Mode()&os.ModeSymlink != 0 {
			return nil, sftp.ErrSSHFxPermissionDenied
		}
		return fileList{info}, nil
	}
	child, err := openBrowseDir(dir, name)
	if err != nil {
		return nil, err
	}
	defer child.Close()
	entries, err := fs.ReadDir(child.FS(), ".")
	if err != nil {
		return nil, browseError(err)
	}
	list := make(fileList, 0, len(entries))
	for _, entry := range entries {
		if isUploadName(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, browseError(err)
		}
		list = append(list, info)
	}
	return list, nil
}

func (b browseFS) openParent(clientPath string) (*os.Root, string, error) {
	name := strings.TrimPrefix(path.Clean("/"+clientPath), "/")
	if name == "" {
		name = "."
	}
	for component := range strings.SplitSeq(name, "/") {
		if isUploadName(component) {
			return nil, "", sftp.ErrSSHFxPermissionDenied
		}
	}
	if _, err := filepath.Localize(name); err != nil {
		return nil, "", sftp.ErrSSHFxNoSuchFile
	}
	dir := b.root
	for {
		component, rest, more := strings.Cut(name, "/")
		if !more {
			return dir, component, nil
		}
		child, err := openBrowseDir(dir, component)
		b.closeDir(dir)
		if err != nil {
			return nil, "", err
		}
		dir, name = child, rest
	}
}

func (b browseFS) closeDir(dir *os.Root) {
	if dir != b.root {
		dir.Close()
	}
}

func openBrowseDir(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, browseError(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	if !info.IsDir() {
		return nil, sftp.ErrSSHFxNoSuchFile
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, browseError(err)
	}
	// Verify the directory handle before using it, in case the entry changed after Lstat.
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	return dir, nil
}

// Only send protocol errors so filesystem error messages cannot expose host paths.
func browseError(err error) error {
	switch {
	case os.IsNotExist(err):
		return sftp.ErrSSHFxNoSuchFile
	case os.IsPermission(err):
		return sftp.ErrSSHFxPermissionDenied
	default:
		return sftp.ErrSSHFxFailure
	}
}

type readHandle struct{ file *os.File }

func (h readHandle) ReadAt(buf []byte, offset int64) (int, error) {
	n, err := h.file.ReadAt(buf, offset)
	if err != nil && err != io.EOF {
		err = browseError(err)
	}
	return n, err
}

func (h readHandle) Close() error {
	if err := h.file.Close(); err != nil {
		return browseError(err)
	}
	return nil
}

type fileList []os.FileInfo

func (list fileList) ListAt(dst []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(list)) {
		return 0, io.EOF
	}
	n := copy(dst, list[offset:])
	if n < len(dst) {
		return n, io.EOF
	}
	return n, nil
}
