package main

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"time"
)

func (b managerBinary) move(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	recheck := false
	err = retryManagerFile(func() error {
		if recheck {
			// Never rename a different file that took this name while locked.
			if e := b.checkOnce(from); e != nil {
				return e
			}
		}
		recheck = true
		return windows.MoveFileEx(src, dst, 0)
	})
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

func managerLockBusy(err error) bool { return errors.Is(err, windows.ERROR_ALREADY_EXISTS) }

// A just-exited executable or virus scanner can delay reads, renames and deletion.
func retryManagerFile(fn func() error) error {
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := fn()
		if err == nil || !managerFileLocked(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func managerFileLocked(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
		errors.Is(err, windows.ERROR_DIR_NOT_EMPTY) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
