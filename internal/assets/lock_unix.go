//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package assets

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func openLocalImage(root *os.Root, filename string) (*os.File, error) {
	return root.Open(filename)
}

func tryLock(file *os.File) (bool, error) {
	err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
