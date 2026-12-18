package server

import (
	"io"
	"os"
	"testing"

	"github.com/pkg/sftp"
)

func TestBrowseFileread(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("sub/file", []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	const (
		read   = 0x01 // SSH_FXF_READ
		create = 0x08 // SSH_FXF_CREAT
		excl   = 0x20 // SSH_FXF_EXCL
	)
	b := browseFS{root}
	for _, tc := range []struct {
		name  string
		path  string
		flags uint32
		err   error
	}{
		{"regular file", "/sub/file", read, nil},
		{"directory", "/sub", read, sftp.ErrSSHFxPermissionDenied},
		{"missing entry", "/sub/missing", read, sftp.ErrSSHFxNoSuchFile},
		{"file as parent", "/sub/file/child", read, sftp.ErrSSHFxNoSuchFile},
		{"create", "/new", read | create, sftp.ErrSSHFxPermissionDenied},
		{"exclusive flag", "/sub/file", read | excl, sftp.ErrSSHFxPermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := b.Fileread(&sftp.Request{Filepath: tc.path, Flags: tc.flags})
			if err != tc.err {
				t.Fatalf("Fileread = %v, want %v", err, tc.err)
			}
			if tc.err != nil {
				return
			}
			defer r.(io.Closer).Close()
			buf := make([]byte, 3)
			if n, err := r.ReadAt(buf, 1); n != 2 || err != io.EOF || string(buf[:n]) != "bc" {
				t.Fatalf("ReadAt = (%q, %v), want (%q, EOF)", buf[:n], err, "bc")
			}
			if _, err := r.ReadAt(buf, -1); err != sftp.ErrSSHFxFailure {
				t.Errorf("ReadAt with negative offset = %v, want protocol failure", err)
			}
		})
	}
}

func TestFileListPagination(t *testing.T) {
	entry, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	list := fileList{entry, entry, entry}
	for _, tc := range []struct {
		name   string
		offset int64
		want   int
		err    error
	}{{"full batch", 0, 2, nil}, {"partial batch", 2, 1, io.EOF}, {"exhausted", 3, 0, io.EOF}} {
		t.Run(tc.name, func(t *testing.T) {
			if n, err := list.ListAt(make([]os.FileInfo, 2), tc.offset); n != tc.want || err != tc.err {
				t.Errorf("ListAt = (%d, %v), want (%d, %v)", n, err, tc.want, tc.err)
			}
		})
	}
}
