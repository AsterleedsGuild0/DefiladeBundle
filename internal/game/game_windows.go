package game

import (
	"errors"
	"fmt"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"os"
	"path/filepath"
	"strings"
	"unsafe"
)

const ManagerArchive = Manager + "-{tag}-windows-amd64.zip"

var DataDir = filepath.Join(os.Getenv("LOCALAPPDATA"), Manager)

func PathKey(p string) string { return strings.ToLower(p) }
func LocalPath(p string) bool {
	return filepath.IsAbs(p) && len(filepath.VolumeName(p)) == 2
}
func CanonicalPath(p string) string { return p }

// gameLocal reports whether the game can open the relative path as a file below its directory.
func Local(p string) bool { return filepath.IsLocal(filepath.FromSlash(p)) }

func Detect() []string {
	var roots []string
	for _, k := range []struct {
		base       registry.Key
		key, value string
	}{{registry.CURRENT_USER, `Software\Valve\Steam`, "SteamPath"}, {registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Valve\Steam`, "InstallPath"}} {
		reg, e := registry.OpenKey(k.base, k.key, registry.QUERY_VALUE)
		if e != nil {
			continue
		}
		v, _, e := reg.GetStringValue(k.value)
		reg.Close()
		if e == nil {
			roots = append(roots, v)
		}
	}
	return SteamGames(roots...)
}
func Runtime(string) environment { return environment{} }
func UserModRoot(string) string {
	if base := os.Getenv("APPDATA"); base != "" {
		return filepath.Join(base, "Godot", "app_userdata", "Defilade")
	}
	return ""
}
func Running() (bool, error) {
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return false, e
	}
	defer windows.CloseHandle(h)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for e = windows.Process32First(h, &entry); e == nil; e = windows.Process32Next(h, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), Executable) {
			return true, nil
		}
	}
	if !errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return false, e
	}
	return false, nil
}

// Inspect every existing ancestor, including junctions above the selected directory.
func Checked(root, p string) (string, error) {
	if !SafePath(p) || !filepath.IsAbs(root) {
		return "", fmt.Errorf("非法路径 %q", p)
	}
	target := filepath.Join(root, filepath.FromSlash(p))
	for q := target; filepath.Dir(q) != q; q = filepath.Dir(q) {
		ptr, e := windows.UTF16PtrFromString(q)
		if e != nil {
			return "", e
		}
		a, e := windows.GetFileAttributes(ptr)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return "", fmt.Errorf("不操作链接：%s", q)
		}
	}
	return target, nil
}
func FreeSpace(dir string) (uint64, error) {
	var free uint64
	ptr, e := windows.UTF16PtrFromString(dir)
	if e != nil {
		return 0, e
	}
	e = windows.GetDiskFreeSpaceEx(ptr, &free, nil, nil)
	return free, e
}
func LockGame(root string) (func(), error) {
	key, _ := windows.UTF16PtrFromString(`Local\DefiladeManager-` + storage.Digest([]byte(PathKey(root))))
	h, e := windows.CreateMutex(nil, false, key)
	unlock := func() {
		if h != 0 {
			windows.CloseHandle(h)
		}
	}
	if e != nil {
		unlock()
		return nil, e
	}
	return unlock, nil
}
