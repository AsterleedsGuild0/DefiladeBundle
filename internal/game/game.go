package game

import (
	"errors"
	"fmt"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const SteamApp = "5246700"
const Executable = "Defilade.exe"

// environment describes the compatibility layer a game runs in. It stays empty where the game runs natively.
type environment struct{ Label, Prefix, UserData string }

var vdf = regexp.MustCompile(`(?mi)^\s*"(path|installdir)"\s+"([^"\r\n]+)"`)

func SteamGames(roots ...string) []string {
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
			dir := installDir(apps)
			if dir == "" {
				dir = "Defilade"
			}
			p, e := Path(filepath.Join(apps, "common", dir))
			if e == nil && !slices.ContainsFunc(games, func(g string) bool { return SamePath(g, p) }) {
				games = append(games, p)
			}
		}
	}
	return games
}
func installDir(apps string) string {
	b, _ := os.ReadFile(filepath.Join(apps, "appmanifest_"+SteamApp+".acf"))
	for _, a := range vdf.FindAllStringSubmatch(string(b), -1) {
		if strings.EqualFold(a[1], "installdir") && SafePath(a[2]) && !strings.Contains(a[2], "/") {
			return a[2]
		}
	}
	return ""
}

// Discovery accepts a default folder without a manifest; launching by app ID must not.
func SteamInstall(root string, detected []string) bool {
	if !slices.ContainsFunc(detected, func(p string) bool { return SamePath(p, root) }) {
		return false
	}
	dir := installDir(filepath.Dir(filepath.Dir(root)))
	return dir != "" && SamePath(dir, filepath.Base(root))
}

func SamePath(a, b string) bool { return PathKey(a) == PathKey(b) }
func Path(input string) (string, error) {
	p := filepath.Clean(strings.Trim(strings.TrimSpace(input), `"`))
	if !LocalPath(p) {
		return "", errors.New("请选择本机游戏目录")
	}
	p = CanonicalPath(p)
	for _, f := range []string{Executable, DLL} {
		name, e := Checked(p, f)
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
func CheckClosed(root string) error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	if rel, e := filepath.Rel(root, exe); e == nil && filepath.IsLocal(rel) {
		return errors.New("请将管理器移至游戏目录外")
	}
	running, e := Running()
	if e != nil {
		return e
	}
	if running {
		return errors.New("请先关闭游戏")
	}
	return nil
}
func Current(root, p string) (string, error) {
	f, e := Checked(root, p)
	if e != nil {
		return "", e
	}
	h, e := storage.HashFile(f)
	if os.IsNotExist(e) {
		return "", nil
	}
	return h, e
}

const Manager = "DefiladeModManager"
const DLL = "libgodotsteam.windows.template_release.x86_64.dll"

func SafePath(p string) bool {
	if !fs.ValidPath(p) || p == "." || strings.ContainsAny(p, `\:<>"|?*`+"\x00") || !Local(p) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.TrimRight(part, " .") != part || strings.Contains(part, "~") {
			return false
		}
	}
	return true
}
