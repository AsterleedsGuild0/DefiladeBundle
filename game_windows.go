package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unsafe"
)

var dataDir = filepath.Join(os.Getenv("LOCALAPPDATA"), manager)
var vdf = regexp.MustCompile(`(?mi)^\s*"(path|installdir)"\s+"([^"\r\n]+)"`)

func steamGames(roots ...string) []string {
	var games []string
	for _, root := range roots {
		libs := []string{root}
		b, _ := os.ReadFile(filepath.Join(root, "steamapps/libraryfolders.vdf"))
		for _, a := range vdf.FindAllStringSubmatch(string(b), -1) {
			if strings.EqualFold(a[1], "path") {
				libs = append(libs, strings.ReplaceAll(a[2], `\\`, `\`))
			}
		}
		for _, lib := range libs {
			if !filepath.IsAbs(lib) {
				continue
			}
			apps := filepath.Join(lib, "steamapps")
			dir := "Defilade"
			b, _ = os.ReadFile(filepath.Join(apps, "appmanifest_5246700.acf"))
			for _, a := range vdf.FindAllStringSubmatch(string(b), -1) {
				if strings.EqualFold(a[1], "installdir") && safePath(a[2]) && !strings.Contains(a[2], "/") {
					dir = a[2]
					break
				}
			}
			p, e := gamePath(filepath.Join(apps, "common", dir))
			if e == nil && !slices.ContainsFunc(games, func(g string) bool { return strings.EqualFold(g, p) }) {
				games = append(games, p)
			}
		}
	}
	return games
}
func detect() []string {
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
	return steamGames(roots...)
}
func gamePath(input string) (string, error) {
	p := filepath.Clean(strings.Trim(strings.TrimSpace(input), `"`))
	if !filepath.IsAbs(p) || len(filepath.VolumeName(p)) != 2 {
		return "", errors.New("请选择本机游戏目录")
	}
	for _, f := range []string{"Defilade.exe", dll} {
		name, e := checked(p, f)
		if e != nil {
			return "", e
		}
		st, e := os.Stat(name)
		if e != nil || !st.Mode().IsRegular() {
			return "", fmt.Errorf("游戏目录缺少 %s", f)
		}
	}
	return p, nil
}
func gameClosed(root string) error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	if rel, e := filepath.Rel(root, exe); e == nil && filepath.IsLocal(rel) {
		return errors.New("请将管理器移至游戏目录外")
	}
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(h)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for e = windows.Process32First(h, &entry); e == nil; e = windows.Process32Next(h, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "Defilade.exe") {
			return errors.New("请先关闭游戏")
		}
	}
	if !errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return e
	}
	return nil
}

// Inspect every existing ancestor, including junctions above the selected directory.
func checked(root, p string) (string, error) {
	if !safePath(p) || !filepath.IsAbs(root) {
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
func atomicWrite(dst string, r io.Reader) error {
	dir := filepath.Dir(dst)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".dfm-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = io.Copy(f, r)
	if e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), dst)
}
func copyAtomic(src, dst string) error {
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	return atomicWrite(dst, f)
}
func saveJSON(dst string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	return atomicWrite(dst, bytes.NewReader(b))
}
func loadJSON(path string, v any) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}
func current(root, p string) (string, error) {
	f, e := checked(root, p)
	if e != nil {
		return "", e
	}
	h, e := hashFile(f)
	if os.IsNotExist(e) {
		return "", nil
	}
	return h, e
}
