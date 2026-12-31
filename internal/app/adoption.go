package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	plugin "github.com/AsterleedsGuild0/DefiladeBundle/internal/mod"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The matching pre-SE copies are the restore baseline, never trust a DLL by filename alone.
const sentryOriginal = "ffe77c03e570968b34f0302503927bad00912e9fe2ce52b46b8c65080199d7c8"
const se132DLL = "4dcc402795f83e68e78d444374bbd26c5b4e13b5010fe1314adbe0cadffe422a"

var errSEBackup = errors.New("缺少可信的 Sentry 原件，无法停用或卸载 DefiladeSE。请通过 Steam 验证游戏文件，再点击检查更新")

func validModDir(rel string) bool {
	if !platform.SafePath(rel) || !strings.HasPrefix(rel, "mods/") || strings.Count(rel, "/") > 3 {
		return false
	}
	for _, part := range strings.Split(rel, "/")[1:] {
		if strings.HasPrefix(part, ".") || strings.EqualFold(part, "DefiladeSE") || strings.EqualFold(part, "dumps") || strings.EqualFold(part, "__MACOSX") {
			return false
		}
	}
	return true
}

// Keep the logical transaction key stable even for a wrapped or user-data install.
func (s state) target(id, name string) (string, string) {
	meta := s.Details[id]
	if meta.Directory == "" {
		return s.Root, name
	}
	root := s.Root
	if meta.UserData {
		root = platform.UserModRoot(s.Root)
	}
	return root, meta.Directory + strings.TrimPrefix(name, pluginDir(id))
}
func (s state) ownsSEDir(dir string) bool {
	for id := range s.Components {
		if kinds.IsSE(id) && id != kinds.SE {
			root, rel := s.target(id, pluginDir(id))
			if root == s.Root && strings.EqualFold(dir, rel) {
				return true
			}
		}
	}
	return false
}

func (p *plan) adoptCore(ext externalMod) error {
	if !validTag(ext.Version) {
		return errors.New("无法识别 DefiladeSE 版本")
	}
	for _, name := range []string{seDLL, seDir + "core/DefiladeSE.gd", seDir + "core/DefiladeAPI.gd", seDir + "core/UnitKit.gd", seDir + "ui/ModMenu.gd"} {
		b, e := readExternal(p.old.Root, name)
		if os.IsNotExist(e) && strings.HasSuffix(name, "/UnitKit.gd") {
			continue
		}
		if e != nil {
			return e
		}
		if len(b) == 0 {
			return fmt.Errorf("空文件：%s", name)
		}
		h := storage.Digest(b)
		if name == seDLL && h != se132DLL && (!bytes.HasPrefix(b, []byte("MZ")) || !bytes.Contains(b, []byte("DefiladeSE"))) {
			return errors.New("无法确认当前 Sentry DLL 是 DefiladeSE，未接管")
		}
		p.next.Files[name] = owned{ID: kinds.SE, Hash: h}
		p.originals[h] = b
	}
	p.next.Components[kinds.SE] = component{"DefiladeSE", adoptedSource, ext.Version}
	p.next.SENeedsOriginal = true
	return nil
}
func (p *plan) recoverSentry() {
	for _, name := range []string{seDLL, "libsentry_orig.dll", riptideBackup + seDLL} {
		f, e := platform.Checked(p.old.Root, name)
		if e != nil {
			continue
		}
		if h, e := storage.HashFile(f); e != nil || h != sentryOriginal {
			continue
		}
		b, e := os.ReadFile(f)
		if e != nil || storage.Digest(b) != sentryOriginal {
			continue
		}
		currentDLL := p.next.Files[seDLL]
		currentDLL.Original = sentryOriginal
		p.next.Files[seDLL] = currentDLL
		p.originals[sentryOriginal] = b
		p.next.SENeedsOriginal = false
		if name == seDLL {
			if p.next.Disabled == nil {
				p.next.Disabled = map[string]bool{}
			}
			p.next.Disabled[kinds.SE] = true
		}
		return
	}
}

func modAsset(rel string, m plugin.Manifest) bool {
	if rel == "mod.json" || m.Entry != nil && rel == *m.Entry || slices.Contains(m.Packs, rel) || rel == m.Patches {
		return true
	}
	switch strings.ToLower(path.Ext(rel)) {
	case ".gd", ".gdshader", ".tres", ".tscn", ".res", ".scn", ".pck", ".webp", ".png", ".jpg", ".jpeg", ".svg", ".ogg", ".wav", ".ttf", ".otf", ".glb", ".gltf", ".obj", ".mesh":
		return true
	case ".bin":
		return strings.HasPrefix(rel, "models/")
	case ".json":
		return len(rel) == len("en.json") || strings.HasPrefix(rel, "default_")
	}
	return false
}

func inventory(id string, ext externalMod) (map[string]owned, error) {
	data, e := readExternal(ext.root, ext.rel+"/mod.json")
	if e != nil {
		return nil, e
	}
	m, e := plugin.DecodeManifest(data, ext.rel, true)
	if e != nil || kinds.SE+m.ID != id || !validTag(ext.Version) || ext.Version != "v"+strings.TrimPrefix(m.Version, "v") || m.Name != ext.Name {
		return nil, fmt.Errorf("%s 清单或版本无效", ext.Name)
	}
	prefix := pluginDir(id) + "/"
	files := map[string]owned{}
	// A matching archive beside the extracted directory gives an exact file list.
	var packaged map[string][]byte
	if archive, err := platform.Checked(ext.root, ext.rel+".zip"); err == nil {
		if st, err := os.Stat(archive); err == nil && st.Mode().IsRegular() {
			bs, err := readPackages(context.Background(), archive)
			if err != nil {
				return nil, err
			}
			for _, b := range bs {
				if b.id == id && b.Version == ext.Version && bytes.Equal(data, b.files[prefix+"mod.json"]) {
					packaged = b.files
					break
				}
			}
		}
	}
	dir, e := platform.Checked(ext.root, ext.rel)
	if e != nil {
		return nil, e
	}
	e = filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if file == dir {
			return nil
		}
		sub, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		sub = filepath.ToSlash(sub)
		key := prefix + sub
		if !allowed(id, key) || protectedSE(key) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if _, err := platform.Checked(dir, sub); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("非常规文件：%s", file)
		}
		if packaged != nil {
			if _, ok := packaged[key]; !ok {
				return nil
			}
		} else if !modAsset(sub, m) {
			return nil
		}
		h, err := storage.HashFile(file)
		if err != nil {
			return err
		}
		if packaged != nil && h != storage.Digest(packaged[key]) {
			return fmt.Errorf("文件与同版安装包不符：%s", sub)
		}
		files[key] = owned{ID: id, Hash: h}
		return nil
	})
	if e != nil {
		return nil, e
	}
	for _, ref := range m.Packs {
		if files[prefix+ref].ID != id {
			return nil, fmt.Errorf("%s 缺少资源：%s", ext.Name, ref)
		}
	}
	if m.Entry != nil && *m.Entry != "" && files[prefix+*m.Entry].ID != id ||
		m.Patches != "" && files[prefix+m.Patches].ID != id ||
		m.Entry == nil && len(m.Packs) == 0 && m.Patches == "" && files[prefix+"main.gd"].ID != id {
		return nil, fmt.Errorf("%s 缺少入口或补丁", ext.Name)
	}
	if files[prefix+"mod.json"].Hash != storage.Digest(data) || packaged != nil && len(packaged) != len(files) {
		return nil, fmt.Errorf("%s 文件不完整", ext.Name)
	}
	return files, nil
}

func (p *plan) recordMod(id string, ext externalMod, files map[string]owned) {
	if p.next.Details == nil {
		p.next.Details = map[string]modDetails{}
	}
	if _, tracked := p.old.Components[id]; tracked {
		maps.DeleteFunc(p.next.Files, func(_ string, f owned) bool { return f.ID == id })
	}
	meta := ext.modDetails
	if ext.root != p.old.Root || ext.rel != pluginDir(id) {
		meta.Directory = ext.rel
		meta.UserData = ext.root != p.old.Root
	}
	p.next.Details[id] = meta
	p.next.Components[id] = component{ext.Name, adoptedSource, ext.Version}
	maps.Copy(p.next.Files, files)
}

func (p *plan) adoptPlugins(found map[string]externalMod) error {
	var issues []error
	pendingMods := maps.Clone(found)
	delete(pendingMods, kinds.SE)
	for id, ext := range pendingMods {
		if _, ok := standalone[id]; ok {
			delete(pendingMods, id)
			if err := p.adoptStandalone(id, ext); err != nil {
				issues = append(issues, err)
			}
		}
	}
	if len(pendingMods) > 0 && p.next.Components[kinds.SE].Version == "" {
		return errors.Join(append(issues, errors.New("请先安装 DefiladeSE，再接管已有模组"))...)
	}
	for len(pendingMods) > 0 {
		before := len(pendingMods)
		for id, ext := range pendingMods {
			if slices.ContainsFunc(ext.Depends, func(dep string) bool { return p.next.Components[kinds.SE+dep].Version == "" }) {
				continue
			}
			delete(pendingMods, id)
			if !validModDir(ext.rel) {
				continue
			}
			files, e := inventory(id, ext)
			if e != nil {
				issues = append(issues, e)
				continue
			}
			p.recordMod(id, ext, files)
		}
		if len(pendingMods) == before {
			for _, ext := range pendingMods {
				issues = append(issues, fmt.Errorf("%s 缺少依赖或存在循环依赖", ext.Name))
			}
			break
		}
	}
	return errors.Join(issues...)
}

// Adoption stores hashes and verified backups only. No file in the game is written.
func adoptSE(s state, found map[string]externalMod) (state, error) {
	if len(found) == 0 && !s.SENeedsOriginal || pending(s.Root) || !s.Migrated && hasLegacy(s.Root) {
		return s, nil
	}
	var issues error
	result := s
	err := withLock(s.Root, func() error {
		if _, e := platform.Path(s.Root); e != nil {
			return e
		}
		disk, e := readState(s.Root)
		if e != nil {
			return e
		}
		if disk.Generation != s.Generation || pending(s.Root) {
			return errors.New("安装记录已变化，请重新扫描")
		}
		p := newPlan(s)
		if ext, ok := found[kinds.SE]; ok {
			if e := p.adoptCore(ext); e != nil {
				return e
			}
		}
		if p.next.SENeedsOriginal {
			p.recoverSentry()
		}
		issues = p.adoptPlugins(found)
		if maps.Equal(p.next.Components, s.Components) && maps.Equal(p.next.Files, s.Files) && s.SENeedsOriginal == p.next.SENeedsOriginal {
			return nil
		}
		if e := p.next.dependencies(); e != nil {
			return e
		}
		if _, e := p.prepare(); e != nil {
			return e
		}
		if e := storage.SaveJSON(filepath.Join(gameStore(s.Root), stateFile), p.next); e != nil {
			return e
		}
		result = p.next
		return nil
	})
	return result, errors.Join(err, issues)
}
