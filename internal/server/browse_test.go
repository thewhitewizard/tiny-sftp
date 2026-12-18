package server

import (
	"io"
	"os"
	"testing"
)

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
