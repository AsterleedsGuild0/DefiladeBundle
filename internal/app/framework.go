package app

import (
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"golang.org/x/mod/semver"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	seDLL         = "libsentry.windows.release.x86_64.dll"
	seDir         = "mods/DefiladeSE/"
	localImport   = "导入本地 MOD"
	switchMode    = "切换加载器"
	localSource   = "本地导入"
	adoptedSource = "自动接管"
)

func pluginDir(id string) string {
	if spec, ok := standalone[id]; ok {
		return spec.dir
	}
	if kinds.IsSE(id) {
		return "mods/" + kinds.RawID(id)
	}
	return "dfl/plugins/" + id
}

var seIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,79}$`)

func validSEID(id string) bool {
	return seIDPattern.MatchString(id) && platform.SafePath(id) && !strings.EqualFold(id, "DefiladeSE") && !strings.EqualFold(id, "dumps")
}
func personal(p string) bool {
	parts := strings.Split(strings.ToLower(p), "/")
	if len(parts) < 3 {
		return false
	}
	switch parts[2] {
	case "saves", "resume.json", "settings.json", "config.json", "user_config.json":
		return true
	}
	return false
}

func protectedSE(p string) bool {
	parts := strings.Split(strings.ToLower(p), "/")
	if len(parts) < 3 {
		return false
	}
	for _, part := range parts[2:] {
		switch part {
		case "saves", "save", "logs", "config", "settings", "userdata", "cache", "autotest", "resume.json", "settings.json", "config.json", "user_config.json":
			return true
		}
	}
	file := parts[len(parts)-1]
	return strings.HasSuffix(file, ".log") || strings.HasSuffix(file, ".sav") || strings.HasSuffix(file, "_report.json") || strings.HasSuffix(file, ".cfg") || strings.HasSuffix(file, ".ini")
}

type modDetails struct {
	Registry                   *registryRecord `json:",omitempty"`
	Requires                   []constraint    `json:",omitempty"`
	Conflicts                  []constraint    `json:",omitempty"`
	PackageHash                string          `json:",omitempty"`
	Directory                  string          `json:",omitempty"`
	UserData                   bool            `json:",omitempty"`
	Author, Description, MinSE string
	Depends                    []string
}

type bundle struct {
	id string
	component
	details   modDetails
	canonical bool
	files     map[string][]byte
}

// Both loaders discover plugins by manifest. Keep scripts and player data in place.
func activationFile(id string) string {
	switch id {
	case kinds.DFL:
		return platform.DLL
	case kinds.SE:
		return seDLL
	case kinds.Hid, kinds.Trainer:
		return standalone[id].loader
	}
	if kinds.IsSE(id) {
		return pluginDir(id) + "/mod.json"
	}
	return pluginDir(id) + "/plugin.json"
}

func (s state) expected(name string) string {
	f := s.Files[name]
	if s.Disabled[f.ID] && name == activationFile(f.ID) {
		return f.Original
	}
	return f.Hash
}
func (s state) checkCore(id string) error {
	if s.Components[id].Version == "" {
		return fmt.Errorf("请先安装 %s", kinds.Category(id))
	}
	for name, f := range s.Files {
		if f.ID != id {
			continue
		}
		if h, e := platform.Current(s.Root, name); e != nil || h != s.expected(name) {
			return fmt.Errorf("请先修复 %s：%s", kinds.Category(id), name)
		}
	}
	return nil
}
func (p *plan) switchLoaders(active []string) error {
	for _, id := range active {
		if !kinds.IsCore(id) || p.old.Components[id].Version == "" {
			return fmt.Errorf("请先安装 %s", kinds.Category(id))
		}
	}
	for id, name := range map[string]string{kinds.DFL: platform.DLL, kinds.SE: seDLL} {
		enable := slices.Contains(active, id)
		if p.old.Components[id].Version == "" || enable != p.old.Disabled[id] {
			continue
		}
		if id == kinds.SE && p.old.SENeedsOriginal {
			return errSEBackup
		}
		if e := p.old.checkCore(id); e != nil {
			return e
		}
		if enable {
			delete(p.next.Disabled, id)
		} else {
			if p.next.Disabled == nil {
				p.next.Disabled = map[string]bool{}
			}
			p.next.Disabled[id] = true
		}
		if e := p.change(name, p.old.Files[name], p.old.expected(name), p.next.expected(name), nil); e != nil {
			return e
		}
	}
	return nil
}
func (p *plan) repairSE() error {
	if p.old.Components[kinds.SE].Version == "" {
		return errors.New("请先导入 DefiladeSE 安装包")
	}
	for name, f := range p.old.Files {
		if f.ID != kinds.SE {
			continue
		}
		h, e := platform.Current(p.old.Root, name)
		if e != nil {
			return e
		}
		if name == seDLL && p.old.SENeedsOriginal && h != f.Hash && h != "" {
			return errSEBackup
		}
		if name == seDLL && h != "" && h != f.Hash && h != f.Original {
			return errors.New("未知 Sentry DLL，未覆盖；请核对 Steam 游戏文件")
		}
		if e = p.change(name, f, h, p.old.expected(name), nil); e != nil {
			return e
		}
	}
	return nil
}
func checkSEPlugins(s state) error {
	if s.SENeedsOriginal {
		return errSEBackup
	}
	if s.Components[kinds.SE].Version == "" {
		return nil
	}
	if user := platform.UserModRoot(s.Root); user != "" {
		for _, m := range findExternal(s, user) {
			if m.root == user {
				return fmt.Errorf("存在未受管的用户模组：%s", m.Name)
			}
		}
	}
	root, e := platform.Checked(s.Root, "mods")
	if e != nil {
		return e
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) && path == root {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(s.Root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if _, err := platform.Checked(s.Root, rel); err != nil {
				return err
			}
			if rel == strings.TrimSuffix(seDir, "/") || strings.Count(rel, "/") > 3 || s.ownsSEDir(rel) {
				return filepath.SkipDir
			}
		} else if strings.EqualFold(d.Name(), "mod.json") || d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("存在未受管的 DefiladeSE 插件：%s，请先移走", rel)
		}
		return nil
	})
}
func (s state) dependencies() error {
	if e := s.registryConstraints(); e != nil {
		return e
	}
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if done, ok := seen[id]; ok {
			if !done {
				return fmt.Errorf("循环依赖：%s", kinds.RawID(id))
			}
			return nil
		}
		seen[id] = false
		m := s.Details[id]
		if s.Components[kinds.SE].Version == "" || semver.Compare(s.Components[kinds.SE].Version, m.MinSE) < 0 {
			return fmt.Errorf("%s 需要 DefiladeSE %s，请先导入加载器", kinds.RawID(id), m.MinSE)
		}
		for _, dep := range m.Depends {
			key := kinds.SE + dep
			if !validSEID(dep) || s.Components[key].Version == "" {
				return fmt.Errorf("%s 依赖 %s，请一并安装或先卸载依赖方", kinds.RawID(id), dep)
			}
			if e := visit(key); e != nil {
				return e
			}
		}
		seen[id] = true
		return nil
	}
	names := map[string]bool{}
	for id := range s.Components {
		if !kinds.IsSE(id) || id == kinds.SE {
			continue
		}
		lower := strings.ToLower(id)
		if names[lower] {
			return fmt.Errorf("目录大小写冲突：%s", kinds.RawID(id))
		}
		names[lower] = true
		if e := visit(id); e != nil {
			return e
		}
	}
	return nil
}
func (p *plan) installPackages(bs []bundle, fix bool) error {
	seen := map[string]bool{}
	for _, b := range bs {
		if seen[b.id] {
			return fmt.Errorf("重复组件：%s", kinds.RawID(b.id))
		}
		seen[b.id] = true
		old, installed := p.old.Components[b.id]
		if installed && old.Source != b.Source && old.Source != adoptedSource && b.id != kinds.Hid {
			return fmt.Errorf("%s 来源冲突，请先卸载", b.Name)
		}
		if installed && newer(old.Version, b.Version) {
			return fmt.Errorf("不能降级 %s", b.Name)
		}
		if b.id == kinds.SE && installed && p.old.Files[seDLL].Original == storage.Digest(b.files[seDLL]) {
			return errors.New("加载器与原件相同，请先检查 Sentry 备份")
		}
		if b.id == kinds.SE && !installed {
			h, e := platform.Current(p.old.Root, seDLL)
			if e != nil {
				return e
			}
			if h == storage.Digest(b.files[seDLL]) {
				return errors.New("检测到手动安装的 DefiladeSE，请先还原原版 Sentry DLL 并移走手动安装的框架")
			}
		}
		if e := p.put(b.id, b.component, b.files, fix && b.id == kinds.Hid); e != nil {
			return e
		}
		if !kinds.IsCore(b.id) {
			if p.next.Details == nil {
				p.next.Details = map[string]modDetails{}
			}
			prev := p.old.Details[b.id]
			b.details.Directory, b.details.UserData = prev.Directory, prev.UserData
			p.next.Details[b.id] = b.details
		}
	}
	if e := p.next.dependencies(); e != nil {
		return e
	}
	if !seen[kinds.SE] && slices.ContainsFunc(bs, func(b bundle) bool { return kinds.IsSE(b.id) }) {
		return p.old.checkCore(kinds.SE)
	}
	return nil
}
