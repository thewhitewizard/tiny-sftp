package server

import (
	"io"
	"os"
	"testing"

	"github.com/pkg/sftp"
)

func TestUploadClose(t *testing.T) {
	const create = 0x02 | 0x08 | 0x10 // SSH_FXF_WRITE | SSH_FXF_CREAT | SSH_FXF_TRUNC
	for _, tc := range []struct {
		name   string
		offset int64
		rival  bool
		want   error
	}{
		{"publish", 0, false, nil},
		{"failed write", -1, false, sftp.ErrSSHFxFailure},
		{"target appeared", 0, true, sftp.ErrSSHFxPermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			writer, err := (browseFS{root}).Filewrite(&sftp.Request{Filepath: "/file", Flags: create})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := writer.WriteAt([]byte("upload"), tc.offset); (err != nil) != (tc.offset < 0) {
				t.Errorf("WriteAt returned %v at offset %d", err, tc.offset)
			}
			if tc.rival {
				if err := root.WriteFile("file", []byte("rival"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.(io.Closer).Close(); err != tc.want {
				t.Errorf("Close returned %v, want %v", err, tc.want)
			}
			entries, err := os.ReadDir(root.Name())
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if isUploadName(entry.Name()) {
					t.Errorf("temporary entry remains: %s", entry.Name())
				}
			}
			got, err := root.ReadFile("file")
			switch {
			case tc.rival && (err != nil || string(got) != "rival"):
				t.Errorf("rival file = %q, %v", got, err)
			case tc.offset < 0 && !os.IsNotExist(err):
				t.Errorf("failed upload published %q, error %v", got, err)
			case tc.want == nil && (err != nil || string(got) != "upload"):
				t.Errorf("published file = %q, %v", got, err)
			}
		})
	}
}
