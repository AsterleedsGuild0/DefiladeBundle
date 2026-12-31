package app

import (
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func steamFixture(t *testing.T, steam string) string {
	t.Helper()
	root := filepath.Join(steam, "steamapps/common/Defilade")
	writeFile(t, root, platform.Executable, "game")
	writeFile(t, root, platform.DLL, "original")
	return root
}

func TestDetectSteamInstallations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	native := steamFixture(t, filepath.Join(home, ".local/share/Steam"))
	flatpak := steamFixture(t, filepath.Join(home, ".var/app/com.valvesoftware.Steam/.local/share/Steam"))
	// The links Steam creates in ~/.steam, and a library reached through a link.
	must(t, os.MkdirAll(filepath.Join(home, ".steam"), 0700))
	for _, name := range []string{"steam", "root"} {
		must(t, os.Symlink(filepath.Join(home, ".local/share/Steam"), filepath.Join(home, ".steam", name)))
	}
	disk := t.TempDir()
	external := steamFixture(t, filepath.Join(disk, "real"))
	must(t, os.Symlink(filepath.Join(disk, "real"), filepath.Join(disk, "link")))
	writeFile(t, home, ".local/share/Steam/steamapps/libraryfolders.vdf", fmt.Sprintf("\"path\"\t\t%q", filepath.Join(disk, "link")))
	if got := platform.Detect(); !slices.Equal(got, []string{native, external, flatpak}) {
		t.Fatal(got)
	}
	if got, e := platform.Path(filepath.Join(home, ".steam/steam/steamapps/common/Defilade")); e != nil || got != native {
		t.Fatal(got, e)
	}
	// A game folder moved to another disk keeps the prefix of its library.
	moved := filepath.Join(disk, "moved")
	must(t, os.Rename(native, moved))
	must(t, os.Symlink(moved, native))
	if got, e := platform.Path(native); e != nil || platform.CompatData(got) != filepath.Join(home, ".local/share/Steam/steamapps/compatdata", platform.SteamApp) {
		t.Fatal(got, e)
	}
}

func TestProtonEnvironment(t *testing.T) {
	steam := t.TempDir()
	root := steamFixture(t, steam)
	data := filepath.Join(steam, "steamapps/compatdata", platform.SteamApp)
	if env := platform.Runtime(root); !strings.Contains(env.Label, "尚未创建") || env.UserData != "" {
		t.Fatal(env)
	}
	if env := platform.Runtime(t.TempDir()); !strings.Contains(env.Label, "不在 Steam 库中") || platform.UserModRoot("/games/Defilade") != "" {
		t.Fatal(env)
	}
	must(t, os.MkdirAll(platform.UserModRoot(root), 0700))
	if env := platform.Runtime(root); !strings.Contains(env.Label, "版本未知") {
		t.Fatal(env)
	}
	for _, c := range []struct{ version, dir, want string }{
		{"11.0-100\n", "/steam/steamapps/common/Proton - Experimental/files/share/fonts/", "Proton - Experimental 11.0-100  "},
		{"GE-Proton9-20", "/steam/compatibilitytools.d/GE-Proton9-20/files/share/fonts/", "：GE-Proton9-20  "},
	} {
		writeFile(t, data, "version", c.version)
		writeFile(t, data, "config_info", c.version+"\n"+c.dir+"\n/steam/lib/\n")
		if env := platform.Runtime(root); !strings.Contains(env.Label, c.want) || env.Prefix != filepath.Join(data, "pfx") || env.UserData != platform.UserModRoot(root) {
			t.Fatal(env)
		}
	}
}

func TestPrefixMods(t *testing.T) {
	steam := t.TempDir()
	root := steamFixture(t, steam)
	s := doAction(t, empty(root), localImport, seFixture(t, "1.3.2"))
	// Libraries on NTFS usually link compatdata to a Linux file system.
	real := t.TempDir()
	must(t, os.Symlink(real, filepath.Join(steam, "steamapps/compatdata")))
	user := platform.UserModRoot(root)
	writeFile(t, user, "mods/demo/mod.json", `{"id":"demo","version":"1.0.0","entry":"boot.gd"}`)
	writeFile(t, user, "mods/demo/boot.gd", "script")
	s, e := adoptSE(s, findExternal(s, user))
	must(t, e)
	if !s.Details[kinds.SE+"demo"].UserData {
		t.Fatal(s.Details)
	}
	update := t.TempDir()
	writeFile(t, update, "mod.json", `{"id":"demo","version":"1.1.0","entry":"boot.gd"}`)
	writeFile(t, update, "boot.gd", "upgrade")
	s = doAction(t, s, localImport, update)
	expect(t, user, "mods/demo/boot.gd", "upgrade")
	if _, e := os.Stat(filepath.Join(root, "mods/demo")); !os.IsNotExist(e) {
		t.Fatal("prefix mod copied into the game")
	}
	// Deleting the prefix is a routine Proton fix and must not block removal.
	must(t, os.RemoveAll(filepath.Join(real, platform.SteamApp)))
	s = doAction(t, s, uninstall, kinds.SE+"demo")
	must(t, integrity(s))
}

func TestCheckedPaths(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "Mods/tide/mod.json", "{}")
	if _, e := platform.Checked(root, "mods/demo/mod.json"); e == nil || !strings.Contains(e.Error(), "大小写冲突") {
		t.Fatal(e)
	}
	if _, e := platform.Checked(root, "Mods/tide/new.gd"); e != nil {
		t.Fatal(e)
	}
	must(t, os.Symlink(t.TempDir(), filepath.Join(root, "dfl")))
	if _, e := platform.Checked(root, "dfl/core.gd"); e == nil || !strings.Contains(e.Error(), "不操作链接") {
		t.Fatal(e)
	}
}

func TestDeviceNames(t *testing.T) {
	for p, want := range map[string]bool{"mods/aux.gd": false, "NUL/x": false, "x/com1": false, "x/console.gd": true, "x/com10.gd": true, "x/my.con": true} {
		if platform.SafePath(p) != want {
			t.Error(p)
		}
	}
}

func TestRunningGame(t *testing.T) {
	root, p := fixture(t)
	for _, arg := range []string{`S:\common\Defilade\Defilade.exe`, "/steam/steamapps/common/Defilade/Defilade.exe"} {
		cmd := exec.Command("sleep", "60")
		cmd.Args[0] = arg
		must(t, cmd.Start())
		// The new arguments appear once the child has replaced its image.
		var e error
		for range 100 {
			if e = platform.CheckClosed(root); e != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if e == nil || p.commit(t.Context(), func(string, float64) {}) == nil {
			t.Error("missed running game", arg)
		}
		cmd.Process.Kill()
		cmd.Wait()
	}
	expect(t, root, platform.DLL, "original")
	unlock, e := platform.LockGame(root)
	must(t, e)
	if p.commit(t.Context(), func(string, float64) {}) == nil {
		t.Fatal("ignored another manager's lock")
	}
	unlock()
	applyPlan(t, p)
}
