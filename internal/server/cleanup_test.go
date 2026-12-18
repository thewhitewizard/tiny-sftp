package server

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSweepUploads(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	dir := uploadPrefix + "directory"
	if err := root.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	type pathCase struct {
		name    string
		removed bool
	}
	paths := []pathCase{
		{uploadPrefix + "root", true},
		{filepath.Join(dir, uploadPrefix+"nested"), true},
		{filepath.Join(dir, "keep"), false},
		{".TINY-SFTP-UPLOAD-keep", false},
	}
	for _, path := range paths {
		if err := root.WriteFile(path.name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if runtime.GOOS != "windows" {
		link := uploadPrefix + "link"
		if err := root.Symlink(filepath.Join(dir, "keep"), link); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, pathCase{link, false})
	}

	if err := sweepUploads(root); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			_, err := root.Lstat(path.name)
			if path.removed && !os.IsNotExist(err) || !path.removed && err != nil {
				t.Errorf("Lstat returned %v, want removed = %t", err, path.removed)
			}
		})
	}
}

func TestSweepUploadsSkipsUnreadableDirectory(t *testing.T) {
	if os.Geteuid() <= 0 {
		t.Skip("requires a non-root Unix user")
	}

	rootPath := t.TempDir()
	blocked := filepath.Join(rootPath, "lost+found")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	hidden := filepath.Join(blocked, uploadPrefix+"hidden")
	stale := filepath.Join(rootPath, "sibling", uploadPrefix+"stale")
	if err := os.Mkdir(filepath.Dir(stale), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{hidden, stale} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(blocked, 0o700); err != nil {
			t.Error(err)
		}
	})

	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := sweepUploads(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Errorf("stale upload in readable directory: got %v, want removed", err)
	}
	if err := os.Chmod(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(hidden); err != nil {
		t.Errorf("upload in unreadable directory: %v", err)
	}
}
