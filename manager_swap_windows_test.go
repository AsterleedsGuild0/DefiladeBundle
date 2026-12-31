package main

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestManagerCleanupTemporaryLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "helper.exe")
	writeFile(t, dir, "helper.exe", "locked")
	writeFile(t, dir, "previous", "recovery backup")
	p, err := windows.UTF16PtrFromString(path)
	must(t, err)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	must(t, err)
	time.AfterFunc(150*time.Millisecond, func() { windows.CloseHandle(h) })
	removeUpdateFile(path)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("helper left behind after lock released: %v", err)
	}
	expect(t, dir, "previous", "recovery backup")
}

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
