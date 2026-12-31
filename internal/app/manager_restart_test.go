package app

import (
	"context"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func managerRelease(hash string) candidate {
	name := strings.ReplaceAll(platform.ManagerArchive, "{tag}", "v2.4.0")
	return candidate{Version: "v2.4.0", Name: name, Hash: hash, URL: "https://github.com/" + project + "/releases/download/v2.4.0/" + name}
}

func TestManagerUpgrade(t *testing.T) {
	for _, v := range []string{"v2.0.0-dev", "v2.0.0-dev.61fd53b4", "v2.3.0-rc.2", "v2.4.0", "v2.10.0", "local", ""} {
		if managerUpgrade(v, "v2.4.0") {
			t.Errorf("offered stable release over %s", v)
		}
	}
	if !managerUpgrade("v2.9.0", "v2.10.0") || managerUpgrade("v2.3.0", "v2.4.0-beta") {
		t.Fatal("incorrect release ordering or channel")
	}
	old := version
	defer func() { version = old }()
	version = "v2.3.0"
	u := managerRelease(storage.Digest([]byte("fixture")))
	if !u.managerUpdate() {
		t.Fatal("stable release not offered")
	}
	for _, mutate := range []func(*candidate){
		func(c *candidate) { c.URL = "https://example.org/" + c.Name },
		func(c *candidate) { c.Hash = "" },
		func(c *candidate) { c.Name = "other.zip" },
	} {
		bad := u
		mutate(&bad)
		if bad.managerUpdate() {
			t.Fatal("non-release asset was offered")
		}
	}
}

func TestManagerUpdateConfirmation(t *testing.T) {
	old, before := version, platform.DataDir
	defer func() { version, platform.DataDir = old, before }()
	platform.DataDir = t.TempDir()
	version = "v2.0.0-dev.61fd53b4"
	a := newDesktop(defaultSettings())
	a.update = managerRelease(storage.Digest([]byte("fixture")))
	tt := ui.NewTester(a.view, 940, 640)
	button := "更新至 v2.4.0"
	if tt.HasText(button) {
		t.Fatal("development build offered stable update")
	}
	version = "v2.3.0"
	a.invalidate()
	tt.Frame()
	must(t, tt.Click(widgets.Pages[6]))
	must(t, tt.Click("启动时检查管理器、DFL 和 MOD 更新"))
	must(t, tt.Click(button))
	if !tt.HasText("下载并重启") || !tt.HasText("更新管理器 · v2.3.0 → v2.4.0") {
		t.Fatal("missing update versions")
	}
	must(t, tt.Click("取消"))
	if a.busy.Peek() || a.confirmUpdate.Peek() || !tt.HasText(button) {
		t.Fatal("cancel did not return to the manager")
	}
	must(t, tt.Click("保存偏好"))
	if a.cfg.CheckUpdates {
		t.Fatal("opening the update dialog discarded an unsaved preference")
	}
	// Even a correctly hashed but invalid release must not close the app.
	writeFile(t, platform.DataDir, "cache/"+a.update.Hash, "fixture")
	must(t, tt.Click(button))
	must(t, tt.Click("下载并重启"))
	deadline := time.Now().Add(3 * time.Second)
	for a.busy.Peek() && time.Now().Before(deadline) {
		runtime.Gosched()
		tt.Frame()
	}
	if a.busy.Peek() || len(a.activity.Peek()) == 0 || a.activity.Peek()[0].Level != "失败" || !tt.HasText(button) {
		t.Fatalf("invalid update did not leave the manager usable: %s", a.status.Peek())
	}
}

// A copied test binary plays each process in the real handoff. Its final
// bytes identify the build, independently of what the helper expects.
func testManagerProcess() {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	f, err := os.Open(exe)
	if err != nil {
		panic(err)
	}
	st, err := f.Stat()
	if err != nil {
		panic(err)
	}
	var tag [6]byte
	_, err = f.ReadAt(tag[:], st.Size()-int64(len(tag)))
	f.Close()
	if err != nil {
		panic(err)
	}
	version = string(tag[:])
	switch os.Args[1] {
	case "--test-prepare":
		if err := prepareManagerUpdate(context.Background(), filepath.Join(platform.DataDir, "release"), managerRelease(os.Args[2])); err != nil {
			panic(err)
		}
	case "--test-no-ack":
		fmt.Fprintln(os.Stdout, "v2.4.0")
		os.Stdin.Read(make([]byte, 1))
	case updateHelper:
		Run(version, "", "", "")
	case updateRestart:
		if !managerUpdateInProgress() {
			panic("manual start could steal the single-instance lock")
		}
		if !confirmHandoff() {
			os.Exit(1)
		}
		cleanUpdateHelper(os.Args[3])
		fmt.Fprint(os.Stderr, version)
	default:
		panic("unexpected handoff")
	}
}

func TestManagerIncompleteHandoff(t *testing.T) {
	path, err := os.Executable()
	must(t, err)
	t.Setenv("DFM_HANDOFF_TEST_DIR", t.TempDir())
	// The child exits after reading the parent's acknowledgement but
	// before confirming the handoff. Do not discard the old executable.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := startManagerProcess(ctx, path, "v2.4.0", "--test-no-ack"); err == nil || !strings.Contains(err.Error(), "未确认接管") {
		t.Fatalf("incomplete handoff: %v", err)
	}
}

func TestManagerProcessHandoff(t *testing.T) {
	exe, err := os.Executable()
	must(t, err)
	program, err := os.ReadFile(exe)
	must(t, err)
	name, license := platform.Manager+".exe", "LICENSE"
	if runtime.GOOS == "linux" {
		name, license = platform.Manager+"/"+platform.Manager, platform.Manager+"/LICENSE"
	}
	for _, tc := range []struct{ name, payload, want string }{
		{"restart", string(program) + "v2.4.0", "v2.4.0"},
		{"unlaunchable", "not an executable", "v2.3.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "管理器 test")
			must(t, os.Mkdir(root, 0700))
			path := filepath.Join(root, filepath.Base(exe))
			must(t, os.WriteFile(path, append(program, "v2.3.0"...), 0700))
			pack := managerFixture(t, runtime.GOOS, managerEntry{name, tc.payload, 0755}, managerEntry{license, "MIT", 0644})
			must(t, os.WriteFile(filepath.Join(root, "release"), pack, 0600))
			writeFile(t, root, "settings.json", "unchanged")
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, path, "--test-prepare", storage.Digest(pack))
			cmd.Env = append(os.Environ(), "DFM_HANDOFF_TEST_DIR="+root)
			cmd.WaitDelay = 10 * time.Second
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != tc.want {
				log, _ := os.ReadFile(filepath.Join(root, "manager.log"))
				t.Fatalf("restart: %v %s; helper: %s", err, out, log)
			}
			expect(t, root, "settings.json", "unchanged")
			files, err := os.ReadDir(root)
			must(t, err)
			for _, f := range files {
				if strings.HasPrefix(f.Name(), updatePrefix) {
					left, _ := os.ReadDir(filepath.Join(root, f.Name()))
					log, _ := os.ReadFile(filepath.Join(root, "manager.log"))
					t.Fatalf("update staging left behind: %s %v; helper: %s", f.Name(), left, log)
				}
			}
		})
	}
}
