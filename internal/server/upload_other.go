//go:build !linux && !darwin

package server

import "os"

func publishUpload(dir *os.Root, temp, target string) error {
	if err := dir.Link(temp, target); err != nil {
		return err
	}
	return dir.Remove(temp)
}
