package main

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const managerArchive = manager + "-{tag}-linux-amd64.tar.gz"

var dataDir = filepath.Join(dataHome(), manager)

// protonTool finds the Proton directory in a line such as ".../Proton 10.0/files/share/fonts/".
var protonTool = regexp.MustCompile(`(?m)/([^/\n]+)/(?:files|dist)/share/fonts/?$`)

// The XDG base directory rules ignore relative values.
func dataHome() string {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local/share")
}
func pathKey(p string) string { return p }
func localPath(p string) bool { return filepath.IsAbs(p) }
func canonicalPath(p string) string {
	// Keep the last element: a game folder linked to another disk still belongs to its Steam library.
	if dir, e := filepath.EvalSymlinks(filepath.Dir(p)); e == nil {
		return filepath.Join(dir, filepath.Base(p))
	}
	return p
}

// Wine keeps the device names of Windows, with or without an extension.
var deviceName = regexp.MustCompile(`(?i)(?:^|/)(?:con|prn|aux|nul|conin\$|conout\$|(?:com|lpt)[0-9¹²³]) *(?:\.[^/]*)?(?:/|$)`)

// gameLocal reports whether the game can open the relative path as a file below its directory.
func gameLocal(p string) bool { return filepath.IsLocal(p) && !deviceName.MatchString(p) }

// Native, Flatpak and Snap installations of Steam.
func detect() []string {
	home, e := os.UserHomeDir()
	if e != nil {
		return nil
	}
	roots := []string{filepath.Join(dataHome(), "Steam")}
	for _, dir := range []string{".local/share/Steam", ".steam/steam", ".steam/root", ".var/app/com.valvesoftware.Steam/.local/share/Steam", "snap/steam/common/.local/share/Steam"} {
		roots = append(roots, filepath.Join(home, dir))
	}
	return steamGames(roots...)
}

// Steam keeps the Proton data of a game in the library that holds the game.
func compatData(root string) string {
	common := filepath.Dir(root)
	apps := filepath.Dir(common)
	if filepath.Base(common) != "common" || filepath.Base(apps) != "steamapps" {
		return ""
	}
	return filepath.Join(apps, "compatdata", steamApp)
}

// The path stays valid while the prefix is missing, so records survive a prefix reset.
func userModRoot(root string) string {
	data := compatData(root)
	if data == "" {
		return ""
	}
	return filepath.Join(data, "pfx/drive_c/users/steamuser/AppData/Roaming/Godot/app_userdata/Defilade")
}
func gameEnvironment(root string) environment {
	if root == "" {
		return environment{}
	}
	data := compatData(root)
	if data == "" {
		return environment{Label: "运行环境：游戏不在 Steam 库中，无法定位 Proton 前缀"}
	}
	env := environment{Label: "运行环境：Proton 前缀尚未创建，从 Steam 启动一次游戏后生成", Prefix: filepath.Join(data, "pfx")}
	if st, e := os.Stat(env.Prefix); e != nil || !st.IsDir() {
		return env
	}
	// Proton writes both files whenever it sets up the prefix.
	b, _ := os.ReadFile(filepath.Join(data, "version"))
	name := strings.TrimSpace(string(b))
	b, _ = os.ReadFile(filepath.Join(data, "config_info"))
	if tool := protonTool.FindSubmatch(b); tool != nil && string(tool[1]) != name {
		name = strings.TrimSpace(string(tool[1]) + " " + name)
	}
	if name == "" {
		name = "Proton 版本未知"
	}
	env.Label = "运行环境：" + name + "  ·  " + env.Prefix
	if st, e := os.Stat(userModRoot(root)); e == nil && st.IsDir() {
		env.UserData = userModRoot(root)
	}
	return env
}

// Match any argument: Steam and Proton carry the game's path before Wine starts it.
func gameRunning() (bool, error) {
	entries, e := os.ReadDir("/proc")
	if e != nil {
		return false, e
	}
	for _, d := range entries {
		if _, e := strconv.Atoi(d.Name()); e != nil {
			continue
		}
		b, e := os.ReadFile(filepath.Join("/proc", d.Name(), "cmdline"))
		if e != nil {
			continue // The process has exited.
		}
		for arg := range strings.SplitSeq(string(b), "\x00") {
			if strings.EqualFold(arg[strings.LastIndexAny(arg, `/\`)+1:], gameExe) {
				return true, nil
			}
		}
	}
	return false, nil
}

// Links above root are common on Linux (/home, ~/.steam, libraries on other disks); links below it are refused.
// Proton matches names without case and prefers an exact match, so a second spelling would hide existing files.
func checked(root, p string) (string, error) {
	if !safePath(p) || !filepath.IsAbs(root) {
		return "", fmt.Errorf("非法路径 %q", p)
	}
	dir := root
	for name := range strings.SplitSeq(p, "/") {
		next := filepath.Join(dir, name)
		st, e := os.Lstat(next)
		if os.IsNotExist(e) {
			entries, e := os.ReadDir(dir)
			if e != nil && !os.IsNotExist(e) {
				return "", e
			}
			for _, d := range entries {
				if strings.EqualFold(d.Name(), name) {
					return "", fmt.Errorf("目录大小写冲突：%s，请改名为 %s", filepath.Join(dir, d.Name()), name)
				}
			}
			break
		}
		if e != nil {
			return "", e
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("不操作链接：%s", next)
		}
		dir = next
	}
	return filepath.Join(root, p), nil
}
func freeSpace(dir string) (uint64, error) {
	var st unix.Statfs_t
	if e := unix.Statfs(dir, &st); e != nil {
		return 0, e
	}
	return st.Bavail * uint64(st.Bsize), nil
}

// The lock lives on the game directory itself, so it leaves no file and ends with the process.
func lockGame(root string) (func(), error) {
	f, e := os.Open(root)
	if e != nil {
		return nil, e
	}
	if e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		f.Close()
		return nil, e
	}
	return func() { f.Close() }, nil
}
