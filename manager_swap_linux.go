package main

import (
	"golang.org/x/sys/unix"
	"os"
)

func managerLockBusy(err error) bool         { return err == unix.EWOULDBLOCK }
func retryManagerFile(fn func() error) error { return fn() }

func (managerBinary) move(from, to string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
