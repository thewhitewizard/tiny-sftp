package server

import (
	"crypto/rand"
	"io"
	"os"
	"strings"
	"sync/atomic"

	"github.com/pkg/sftp"
)

const uploadPrefix = ".tiny-sftp-upload-"

func isUploadName(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), uploadPrefix)
}

func (b browseFS) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	flags := r.Pflags()
	if !flags.Write || !flags.Creat || flags.Append {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	dir, target, err := b.openParent(r.Filepath)
	if err != nil {
		return nil, err
	}
	if _, err := dir.Lstat(target); !os.IsNotExist(err) {
		b.closeDir(dir)
		if err == nil {
			return nil, sftp.ErrSSHFxPermissionDenied
		}
		return nil, browseError(err)
	}
	for {
		temp := uploadPrefix + rand.Text()
		file, err := dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			b.closeDir(dir)
			return nil, browseError(err)
		}
		return &uploadHandle{file: file, dir: dir, temp: temp, target: target, fs: b}, nil
	}
}

type uploadHandle struct {
	file         *os.File
	dir          *os.Root
	temp, target string
	fs           browseFS
	failed       atomic.Bool
	interrupted  atomic.Bool
}

func (h *uploadHandle) WriteAt(buf []byte, offset int64) (int, error) {
	n, err := h.file.WriteAt(buf, offset)
	if err != nil {
		h.failed.Store(true)
		return n, browseError(err)
	}
	return n, nil
}

// The request server calls TransferError before closing an interrupted handle.
func (h *uploadHandle) TransferError(error) { h.interrupted.Store(true) }

func (h *uploadHandle) Close() error {
	defer h.fs.closeDir(h.dir)
	err := h.file.Close()
	if h.interrupted.Load() && !h.failed.Load() {
		return sftp.ErrSSHFxFailure
	}
	if err == nil && !h.failed.Load() {
		err = publishUpload(h.dir, h.temp, h.target)
		if err == nil {
			return nil
		}
	}
	h.dir.Remove(h.temp)
	if err == nil {
		return sftp.ErrSSHFxFailure
	}
	if os.IsExist(err) {
		return sftp.ErrSSHFxPermissionDenied
	}
	return browseError(err)
}

func publishUpload(dir *os.Root, temp, target string) error {
	if err := dir.Link(temp, target); err != nil {
		return err
	}
	return dir.Remove(temp)
}
