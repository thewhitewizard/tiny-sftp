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

func (browseFS) Fileread(*sftp.Request) (io.ReaderAt, error) {
	return nil, sftp.ErrSSHFxPermissionDenied
}

func (browseFS) Filewrite(*sftp.Request) (io.WriterAt, error) {
	return nil, sftp.ErrSSHFxPermissionDenied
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
	name := strings.TrimPrefix(path.Clean("/"+clientPath), "/")
	if name == "" {
		name = "."
	}
	if _, err := filepath.Localize(name); err != nil {
		return nil, sftp.ErrSSHFxNoSuchFile
	}
	dir := b.root
	closeDir := func() {
		if dir != b.root {
			dir.Close()
		}
	}
	defer closeDir()
	for name != "" {
		component, rest, more := strings.Cut(name, "/")
		name = rest
		info, err := dir.Lstat(component)
		if err != nil {
			return nil, browseError(err)
		}
		isLink := info.Mode()&os.ModeSymlink != 0
		if !more && (method == "Lstat" || method == "Stat" && !isLink) {
			return fileList{info}, nil
		}
		if isLink {
			return nil, sftp.ErrSSHFxPermissionDenied
		}
		if !info.IsDir() {
			return nil, sftp.ErrSSHFxNoSuchFile
		}
		child, err := dir.OpenRoot(component)
		if err != nil {
			return nil, browseError(err)
		}
		closeDir()
		dir = child
		// Verify the directory handle before using it, in case the entry was replaced after Lstat.
		opened, err := dir.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			return nil, sftp.ErrSSHFxPermissionDenied
		}
	}
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, browseError(err)
	}
	list := make(fileList, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, browseError(err)
		}
		list = append(list, info)
	}
	return list, nil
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
