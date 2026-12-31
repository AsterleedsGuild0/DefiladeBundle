package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type swapFixture struct {
	target, next, previous string
	original               os.FileInfo
}

func newSwapFixture(t *testing.T) swapFixture {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "更新 目录")
	must(t, os.Mkdir(work, 0700))
	f := swapFixture{
		target:   filepath.Join(root, "Manager.exe"),
		next:     filepath.Join(work, "next"),
		previous: filepath.Join(work, "previous"),
	}
	must(t, os.WriteFile(f.target, []byte("old"), 0750))
	must(t, os.WriteFile(f.next, []byte("new"), 0700))
	info, err := os.Stat(f.target)
	must(t, err)
	f.original = info
	writeFile(t, root, "config.json", "preferences")
	writeFile(t, root, "mods/example/main.gd", "mod")
	writeFile(t, root, "LICENSE", "license")
	t.Cleanup(func() {
		expect(t, root, "config.json", "preferences")
		expect(t, root, "mods/example/main.gd", "mod")
		expect(t, root, "LICENSE", "license")
	})
	return f
}

func (f swapFixture) expectOld(t *testing.T, path string) {
	t.Helper()
	expect(t, "", path, "old")
	info, err := os.Stat(path)
	must(t, err)
	if info.Mode() != f.original.Mode() {
		t.Fatalf("original mode changed: %v -> %v", f.original.Mode(), info.Mode())
	}
}

func TestSwapManagerSuccess(t *testing.T) {
	f := newSwapFixture(t)
	calls := 0
	must(t, swapManager(f.target, f.next, f.previous, func(path string, rollback bool) error {
		calls++
		if path != f.target || rollback {
			t.Fatalf("unexpected launch: %s rollback=%v", path, rollback)
		}
		f.expectOld(t, f.previous)
		expect(t, "", path, "new")
		return nil
	}))
	if calls != 1 {
		t.Fatalf("launches: %d", calls)
	}
	expect(t, "", f.target, "new")
}

func TestSwapManagerReplaceFailure(t *testing.T) {
	f := newSwapFixture(t)
	must(t, os.WriteFile(f.previous, []byte("other backup"), 0600))
	calls := 0
	err := swapManager(f.target, f.next, f.previous, func(path string, rollback bool) error {
		calls++
		if path != f.target || !rollback {
			t.Fatalf("unexpected launch: %s rollback=%v", path, rollback)
		}
		f.expectOld(t, path)
		return nil
	})
	if err == nil || calls != 1 {
		t.Fatalf("launches: %d, error: %v", calls, err)
	}
	expect(t, "", f.previous, "other backup")
	expect(t, "", f.next, "new")
	f.expectOld(t, f.target)
}

func TestSwapManagerRollback(t *testing.T) {
	failed := errors.New("new process exited")
	for _, tc := range []struct {
		name    string
		missing bool
		restart error
	}{
		{"startup failure", false, nil},
		{"new executable removed", true, nil},
		{"restart failure", false, errors.New("old process exited")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSwapFixture(t)
			calls := 0
			err := swapManager(f.target, f.next, f.previous, func(path string, rollback bool) error {
				calls++
				if path != f.target || rollback != (calls == 2) {
					t.Fatalf("launch %d: %s rollback=%v", calls, path, rollback)
				}
				if rollback {
					f.expectOld(t, path)
					return tc.restart
				}
				f.expectOld(t, f.previous)
				expect(t, "", path, "new")
				if tc.missing {
					must(t, os.Remove(path))
				}
				return failed
			})
			if calls != 2 || !errors.Is(err, failed) || (tc.restart != nil && !errors.Is(err, tc.restart)) {
				t.Fatalf("launches: %d, error: %v", calls, err)
			}
			f.expectOld(t, f.target)
			if _, err := os.Lstat(f.previous); !os.IsNotExist(err) {
				t.Fatalf("backup not restored: %v", err)
			}
		})
	}
}

func TestSwapManagerPreservesExternalChanges(t *testing.T) {
	for _, name := range []string{"in-place edit", "replacement", "occupied staging path"} {
		t.Run(name, func(t *testing.T) {
			f := newSwapFixture(t)
			failed := errors.New("startup timeout")
			changed, contents := f.target, "ext"
			err := swapManager(f.target, f.next, f.previous, func(path string, rollback bool) error {
				if rollback {
					t.Fatal("launched an unverified manager")
				}
				switch name {
				case "replacement":
					must(t, os.Rename(path, path+".moved"))
					contents = "new"
				case "occupied staging path":
					changed = f.next
				}
				must(t, os.WriteFile(changed, []byte(contents), 0700))
				return failed
			})
			if !errors.Is(err, failed) || !strings.Contains(err.Error(), f.previous) {
				t.Fatalf("missing original error or backup path: %v", err)
			}
			f.expectOld(t, f.previous)
			expect(t, "", changed, contents)
		})
	}
}
