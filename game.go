package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const steamApp = "5246700"
const gameExe = "Defilade.exe"

// environment describes the compatibility layer a game runs in. It stays empty where the game runs natively.
type environment struct{ Label, Prefix, UserData string }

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
			b, _ = os.ReadFile(filepath.Join(apps, "appmanifest_"+steamApp+".acf"))
			for _, a := range vdf.FindAllStringSubmatch(string(b), -1) {
				if strings.EqualFold(a[1], "installdir") && safePath(a[2]) && !strings.Contains(a[2], "/") {
					dir = a[2]
					break
				}
			}
			p, e := gamePath(filepath.Join(apps, "common", dir))
			if e == nil && !slices.ContainsFunc(games, func(g string) bool { return samePath(g, p) }) {
				games = append(games, p)
			}
		}
	}
	return games
}
func samePath(a, b string) bool { return pathKey(a) == pathKey(b) }
func gamePath(input string) (string, error) {
	p := filepath.Clean(strings.Trim(strings.TrimSpace(input), `"`))
	if !localPath(p) {
		return "", errors.New("请选择本机游戏目录")
	}
	p = canonicalPath(p)
	for _, f := range []string{gameExe, dll} {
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
	running, e := gameRunning()
	if e != nil {
		return e
	}
	if running {
		return errors.New("请先关闭游戏")
	}
	return nil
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
