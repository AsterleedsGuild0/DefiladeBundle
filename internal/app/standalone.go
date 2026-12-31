package app

import (
	"bytes"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"regexp"
	"slices"
	"strings"
)

const (
	trainerDownload = "https://sczmlp.lanzoum.com/b0o0lpded"
	trainerCode     = "1yxe"
	togglePlugin    = "切换 MOD"
)

var builtins = slices.Concat(official, []mod{
	{ID: kinds.Hid, Name: standalone[kinds.Hid].name, Author: "Minidoracat", Homepage: "https://github.com/Minidoracat/Defilade_zh", Provider: "github", Repo: "Minidoracat/Defilade_zh", Archive: "Defilade_zh-win64-{tag}.zip", Source: "官方"},
	{ID: kinds.Trainer, Name: standalone[kinds.Trainer].name, Author: "sczmlp", Homepage: "https://space.bilibili.com/1088936468", Provider: "manual", Source: localSource},
})

func builtinItems() map[string]item {
	rows := make(map[string]item, len(builtins))
	for _, m := range builtins {
		rows[m.ID] = item{Mod: m, Origin: "内置"}
	}
	return rows
}

type standaloneSpec struct {
	name, dir, loader, hash, versionFile, entry string
	assets                                      []string
}

// Only claim known builds and distribution files, never arbitrary DLLs or user files.
var standalone = map[string]standaloneSpec{
	kinds.Hid: {
		"游戏汉化补丁", "defilade_zh", "hid.dll", "d2283bd29a3ff3104d0cf6a2c2547d1ed014772971de8e389c34d91ef7fa87d3", "VERSION", "bootstrap.gd",
		[]string{"credit.gd", "font_patch.gd", "patcher.gd", "translator.gd", "update.gd", "icudt_godot.dat", "messages_zh_CN.json", "patterns_zh_CN.json", "messages_zh_TW.json", "patterns_zh_TW.json", "fonts/NotoSansTC[wght].ttf", "fonts/NotoSansSC[wght].ttf", "licenses/ICU-LICENSE.txt", "licenses/OFL-NotoSansSC.txt", "licenses/OFL-NotoSansTC.txt", "licenses/LICENSE", "licenses/LICENSE-CC-BY-NC-4.0.txt", "licenses/NOTICE-TRANSLATIONS.txt"},
	},
	kinds.Trainer: {
		"单人训练器", "mods/defilade_solo_trainer", "avrt.dll", "0d4b5572cfc3b7d15ea8935d295b3b6ab7ed1d3346012dcefcae05d2ba9bd36f", "core/version_info.gd", "main.gd",
		[]string{"core/guard.gd", "core/settings.gd", "ops/deploy_ops.gd", "ops/drone_guards.gd", "ops/game_ops.gd", "ops/guarded_fpv_drone.gd", "ops/guarded_fpv_pilot.gd", "ops/guarded_scout_drone.gd", "ops/guarded_shahed_drone.gd", "ops/guarded_vehicle_crew.gd", "ops/guards.gd", "ops/scale_ops.gd", "ops/speed_ops.gd"},
	},
}

func (spec standaloneSpec) allows(name string) bool {
	rel, ok := strings.CutPrefix(name, spec.dir+"/")
	return name == spec.loader || ok && (rel == spec.versionFile || rel == spec.entry || slices.Contains(spec.assets, rel))
}

var trainerVersion = regexp.MustCompile(`(?m)^const\s+PLUGIN_VERSION\s*:?=\s*"([^"]+)"`)

func standaloneVersion(id string, data []byte) string {
	if id == kinds.Trainer {
		match := trainerVersion.FindSubmatch(data)
		if len(match) != 2 {
			return ""
		}
		data = match[1]
	}
	return "v" + strings.TrimPrefix(string(bytes.TrimSpace(data)), "v")
}

func (spec standaloneSpec) config() string {
	if spec.dir == "defilade_zh" {
		return spec.dir + "/config.cfg"
	}
	return spec.dir + "/mod.cfg"
}

func standalonePackage(id, base string, files map[string][]byte) (bundle, error) {
	spec := standalone[id]
	version := standaloneVersion(id, files[base+spec.dir+"/"+spec.versionFile])
	if !validTag(version) || storage.Digest(files[base+spec.loader]) != spec.hash {
		return bundle{}, fmt.Errorf("%s 版本无效或 %s 不是已知版本", spec.name, spec.loader)
	}
	b := bundle{id: id, component: component{spec.name, localSource, version}, files: map[string][]byte{}}
	for _, rel := range append([]string{spec.entry, spec.versionFile}, spec.assets...) {
		name := spec.dir + "/" + rel
		data := files[base+name]
		if len(data) == 0 {
			if id == kinds.Hid && rel == "update.gd" {
				continue // Nexus builds omit the in-game updater.
			}
			return bundle{}, fmt.Errorf("%s 安装包缺少 %s", spec.name, name)
		}
		b.files[name] = data
	}
	b.files[spec.loader] = files[base+spec.loader]
	if cfg := spec.config(); len(files[base+cfg]) > 0 {
		b.files[cfg] = files[base+cfg]
	}
	return b, nil
}

func (spec standaloneSpec) discover(s state, id string) (externalMod, bool) {
	data, err := readExternal(s.Root, spec.dir+"/"+spec.versionFile)
	if err != nil {
		return externalMod{}, false
	}
	version := standaloneVersion(id, data)
	if !validTag(version) || s.Components[id].Version == version {
		return externalMod{}, false
	}
	return externalMod{Name: spec.name, Version: version, root: s.Root, rel: spec.dir, modDetails: modDetails{Description: spec.loader}}, true
}

func (p *plan) adoptStandalone(id string, ext externalMod) error {
	spec := standalone[id]
	currentExt, ok := spec.discover(p.old, id)
	if !ok || currentExt.Version != ext.Version {
		return errors.New("独立 MOD 版本已改变，请重新扫描")
	}
	h, err := platform.Current(p.old.Root, spec.loader)
	if err != nil || h != spec.hash && !(p.old.Disabled[id] && h == "") {
		return fmt.Errorf("%s：%s 缺失或不是已知版本，未接管", spec.name, spec.loader)
	}
	files := map[string]owned{spec.loader: {ID: id, Hash: spec.hash}}
	for _, rel := range append([]string{spec.entry, spec.versionFile}, spec.assets...) {
		name := spec.dir + "/" + rel
		hash, err := platform.Current(p.old.Root, name)
		if err != nil {
			return err
		}
		if hash == "" {
			if rel == spec.entry || rel == spec.versionFile {
				return fmt.Errorf("缺少 %s", name)
			}
			continue
		}
		if old := p.next.Files[name]; old.ID != "" && old.ID != id {
			return fmt.Errorf("文件归属冲突：%s", name)
		}
		files[name] = owned{ID: id, Hash: hash}
	}
	if h != "" {
		data, err := readExternal(p.old.Root, spec.loader)
		if err != nil || storage.Digest(data) != spec.hash {
			return fmt.Errorf("%s 校验失败", spec.loader)
		}
		p.originals[h] = data
		delete(p.next.Disabled, id)
	}
	p.recordMod(id, ext, files)
	return nil
}

func (p *plan) toggleMod(ids []string) error {
	if len(ids) != 1 || kinds.IsCore(ids[0]) {
		return errors.New("请选择一个 MOD")
	}
	id := ids[0]
	name := activationFile(id)
	if p.old.Components[id].Version == "" || p.old.Files[name].ID != id {
		return errors.New("未找到受管 MOD 入口")
	}
	if standalone[id].loader != "" {
		if err := p.old.checkCore(id); err != nil {
			return err
		}
	} else {
		h, err := platform.Current(p.old.target(id, name))
		if err != nil || h != p.old.expected(name) {
			return fmt.Errorf("MOD 入口已改变：%s", name)
		}
	}
	if p.old.Disabled[id] {
		delete(p.next.Disabled, id)
	} else {
		if p.next.Disabled == nil {
			p.next.Disabled = map[string]bool{}
		}
		p.next.Disabled[id] = true
	}
	return p.change(name, p.old.Files[name], p.old.expected(name), p.next.expected(name), nil)
}
