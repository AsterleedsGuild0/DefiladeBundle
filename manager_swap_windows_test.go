package main

import (
	"errors"
	"golang.org/x/sys/windows"
	"testing"
	"time"
)

func TestSwapManagerTemporaryLock(t *testing.T) {
	f := newSwapFixture(t)
	failure := errors.New("start failed")
	recovered := false
	err := swapManager(f.target, f.next, f.previous, func(path string, rollback bool) error {
		if rollback {
			recovered = true
			f.expectOld(t, path)
			return nil
		}
		p, e := windows.UTF16PtrFromString(path)
		must(t, e)
		h, e := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
		must(t, e)
		time.AfterFunc(150*time.Millisecond, func() { windows.CloseHandle(h) })
		return failure
	})
	if !errors.Is(err, failure) || !recovered {
		t.Fatalf("locked file prevented recovery: %v", err)
	}
	f.expectOld(t, f.target)
}
