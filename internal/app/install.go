package app

import (
	"context"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type item struct {
	Registry *registryRecord
	Release  *recommendation
	Revision int64
	Mod      mod
	Latest   candidate
	Err      string
	Origin   string
	Conflict bool
}

const (
	install   = "安装 / 更新"
	uninstall = "卸载"
	repair    = "修复"
	clean     = "完全清理"
	migrate   = "接管旧版"
)

func (p *plan) change(name string, f owned, now, after string, data []byte) error {
	if !allowed(f.ID, name) {
		return fmt.Errorf("组件越界：%s", name)
	}
	if now == after {
		return nil
	}
	if after != "" && data == nil && storage.Digest(nil) != after {
		if _, e := verified(p.old.Root, after); e != nil {
			return e
		}
	}
	p.changes[name] = change{name, f.ID, now, after}
	if data != nil {
		p.payload[name] = data
	}
	return nil
}
func (p *plan) remove(name string, configs bool) error {
	f := p.old.Files[name]
	now, e := platform.Current(p.old.target(f.ID, name))
	if e != nil {
		return e
	}
	if name == teamsConfig && !configs {
		p.kept = append(p.kept, name)
		return nil
	}
	if now != p.old.expected(name) && (now != "" || name == platform.DLL || name == seDLL && f.Original != "") && name != teamsConfig {
		return fmt.Errorf("文件被外部修改：%s", name)
	}
	if e = p.change(name, f, now, f.Original, nil); e != nil {
		return e
	}
	delete(p.next.Files, name)
	return nil
}
func (p *plan) put(id string, c component, files map[string][]byte, fix bool) error {
	for name, f := range p.old.Files {
		if f.ID == id {
			if _, ok := files[name]; !ok {
				if e := p.remove(name, false); e != nil {
					return e
				}
			}
		}
	}
	for name, data := range files {
		if !allowed(id, name) {
			return fmt.Errorf("不允许的文件：%s", name)
		}
		now, e := platform.Current(p.old.target(id, name))
		if e != nil {
			return e
		}
		// Seed defaults once, without claiming the player's configuration.
		if spec, ok := standalone[id]; ok && name == spec.config() {
			if now != "" {
				p.kept = append(p.kept, name)
			} else if e := p.change(name, owned{ID: id}, "", storage.Digest(data), data); e != nil {
				return e
			}
			continue
		}
		old, tracked := p.next.Files[name]
		if tracked && old.ID != id {
			return fmt.Errorf("所有权冲突：%s", name)
		}
		if name == teamsConfig || name == marker {
			if now != "" {
				p.kept = append(p.kept, name)
				continue
			}
		}
		if tracked && now != "" && now != p.next.expected(name) && (!fix || name == platform.DLL || name == backupDLL || name == standalone[id].loader || name == seDLL && now != old.Original) {
			return fmt.Errorf("文件已更改：%s", name)
		}
		if !tracked {
			if now != "" && p.old.Components[id].Source == adoptedSource && now == storage.Digest(data) {
				// An exact match in a supplied package establishes file ownership.
				old = owned{ID: id, Hash: now}
				p.next.Files[name] = old
				continue
			}
			if now != "" && name != platform.DLL && name != report && name != seDLL {
				return fmt.Errorf("存在未接管文件：%s", name)
			}
			old = owned{ID: id, Original: now}
		}
		old.Hash = storage.Digest(data)
		disabledEntry := p.next.Disabled[id] && name == activationFile(id)
		if id == kinds.SE || name == standalone[id].loader || disabledEntry {
			p.originals[old.Hash] = data
		}
		if disabledEntry {
			if now != old.Original {
				return fmt.Errorf("已停用的组件原件已变化：%s", name)
			}
		} else if e = p.change(name, old, now, old.Hash, data); e != nil {
			return e
		}
		p.next.Files[name] = old
	}
	p.next.Components[id] = c
	return nil
}
func (p *plan) loader(d loader, files map[string][]byte, fix bool) error {
	s := p.old
	if d.API != 2 || d.Revision < s.Revision {
		return errors.New("不能降级或安装不兼容的 DFL")
	}
	if storage.Digest(files[platform.DLL]) != d.Files[platform.DLL] {
		return errors.New("加载器摘要错误")
	}
	now, e := platform.Current(s.Root, platform.DLL)
	if e != nil {
		return e
	}
	var original string
	rebase := s.Revision > 0 && now != s.expected(platform.DLL)
	if s.Revision == 0 || rebase {
		if !slices.Contains(d.Originals, now) {
			return errors.New("未知游戏 DLL，未覆盖；请验证游戏或接管旧版")
		}
		if rebase {
			if !fix {
				return errors.New("Steam 已恢复已知原版，请选择修复，重新建立备份基线")
			}
			p.next.Files[platform.DLL] = owned{ID: kinds.DFL, Hash: now, Original: now}
			p.kept = append(p.kept, "当前 Steam 原版作为新还原基线："+now)
		}
		original = filepath.Join(s.Root, platform.DLL)
	} else {
		original, e = verified(s.Root, s.Files[platform.DLL].Original)
		if e != nil {
			return e
		}
	}
	b, e := os.ReadFile(original)
	if e != nil {
		return e
	}
	if (s.Revision == 0 || rebase) && storage.Digest(b) != now {
		return errors.New("原版已改变")
	}
	files[backupDLL] = b
	if e = p.put(kinds.DFL, component{"DFL", "官方", fmt.Sprintf("r%d", d.Revision)}, files, fix); e != nil {
		return e
	}
	if p.next.Files[platform.DLL].Original != storage.Digest(b) {
		return errors.New("原件校验冲突")
	}
	p.next.Revision = d.Revision
	return nil
}
func checkPlugins(s state) error {
	dir, e := platform.Checked(s.Root, "dfl/plugins")
	if e != nil {
		return e
	}
	list, e := os.ReadDir(dir)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	for _, d := range list {
		if !d.IsDir() && d.Type()&os.ModeSymlink == 0 {
			continue
		}
		id := d.Name()
		if _, ok := s.Components[id]; !ok {
			return fmt.Errorf("存在未受管 DFL 插件 %s，已保留加载器", id)
		}
		if _, e = platform.Checked(s.Root, "dfl/plugins/"+id); e != nil {
			return e
		}
	}
	return nil
}
func (p *plan) drop(ids []string, configs bool) error {
	if slices.Contains(ids, kinds.DFL) {
		if e := checkPlugins(p.old); e != nil {
			return e
		}
		for id := range p.old.Components {
			if kinds.For(id) == kinds.DFL && !slices.Contains(ids, id) {
				return fmt.Errorf("%s 仍依赖 DFL", id)
			}
		}
		p.next.Revision = 0
	}
	if slices.Contains(ids, kinds.SE) {
		if p.old.SENeedsOriginal {
			return errSEBackup
		}
		if e := checkSEPlugins(p.old); e != nil {
			return e
		}
	}
	for name, f := range p.old.Files {
		if slices.Contains(ids, f.ID) {
			if e := p.remove(name, configs); e != nil {
				return e
			}
		}
	}
	for _, id := range ids {
		delete(p.next.Components, id)
		delete(p.next.Disabled, id)
		delete(p.next.Details, id)
	}
	return p.next.dependencies()
}
func integrity(s state) error {
	return integrityAt(s, gameStore(s.Root))
}
func integrityAt(s state, dir string) error {
	for h := range originals(s) {
		if _, e := verifiedAt(dir, h); e != nil {
			return e
		}
	}
	return integrityWithoutBackup(s)
}
func integrityWithoutBackup(s state) error {
	var bad []string
	for name, f := range s.Files {
		h, e := platform.Current(s.target(f.ID, name))
		if e != nil {
			return e
		}
		if h != s.expected(name) && name != teamsConfig {
			bad = append(bad, name)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return fmt.Errorf("文件异常：%s", strings.Join(bad, "、"))
	}
	if len(s.Files) == 0 {
		return errors.New("无受管文件")
	}
	return nil
}
func (n *network) build(ctx context.Context, s state, action string, ids []string, items map[string]item, d loader, configs bool) (*plan, error) {
	if _, e := platform.Path(s.Root); e != nil {
		return nil, e
	}
	if e := platform.CheckClosed(s.Root); e != nil {
		return nil, e
	}
	if pending(s.Root) {
		return nil, errors.New("请先恢复中断的事务")
	}
	p := newPlan(s)
	if action == migrate {
		return n.migration(ctx, s, d)
	}
	if action == clean || action == uninstall {
		if action == clean {
			ids = slices.Collect(maps.Keys(s.Components))
			for _, f := range s.Files {
				if !slices.Contains(ids, f.ID) {
					ids = append(ids, f.ID)
				}
			}
		} else {
			for id := range s.Components {
				if slices.Contains(ids, kinds.For(id)) && !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		return p, p.drop(ids, configs && action == clean)
	}
	if !s.Migrated && hasLegacy(s.Root) {
		return nil, errors.New("检测到旧整合包，请先接管")
	}
	if action == togglePlugin {
		return p, p.toggleMod(ids)
	}
	if action == restoreRiptide {
		return p, p.restoreRiptideMods(ctx)
	}
	if action == install && slices.Contains(ids, kinds.Trainer) {
		ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == kinds.Trainer })
		if len(ids) == 0 {
			return p, nil
		}
	}
	if action == switchMode {
		return p, p.switchLoaders(ids)
	}
	if action == repair && slices.Contains(ids, kinds.SE) {
		return p, p.repairSE()
	}
	var packages []bundle
	if _, e := n.registry(ctx, false); e != nil {
		return nil, e
	}
	if action == localImport {
		for _, src := range ids {
			group, e := n.importPackage(ctx, src, items, p)
			if e != nil {
				return nil, e
			}
			packages = append(packages, group...)
		}
		ids = nil
		for _, b := range packages {
			ids = append(ids, b.id)
		}
	}
	if slices.ContainsFunc(ids, func(id string) bool {
		return kinds.For(id) == kinds.DFL && (action != install || s.Components[id].Source != localSource)
	}) {
		if e := n.ensureDFL(ctx, p, d, action, ids); e != nil {
			return nil, e
		}
	}
	if action != localImport {
		for _, id := range ids {
			if kinds.IsCore(id) {
				continue
			}
			if s.Components[id].Source == localSource && id != kinds.Hid {
				continue
			}
			it, ok := items[id]
			if !ok && s.Components[id].Source == adoptedSource {
				continue
			}
			if !ok || it.Err != "" || it.Latest.URL == "" {
				return nil, fmt.Errorf("%s 暂不可安装：%s", kinds.RawID(id), it.Err)
			}
			if old, installed := s.Components[id]; installed {
				if old.Source != it.Mod.Source && old.Source != adoptedSource && id != kinds.Hid {
					return nil, fmt.Errorf("%s 来源冲突，请先卸载", kinds.RawID(id))
				}
				if action != repair && !it.upgrade(old, s.Details[id]) {
					continue
				}
			}
			if it.Registry != nil {
				if err := n.checkRevision(ctx, it.Revision); err != nil {
					return nil, err
				}
				if reason := n.catalog.revoked(it.Latest.Hash, it.Registry); reason != "" {
					return nil, errors.New(reason)
				}
				p.catalogRevision = it.Revision
			}
			file, e := n.download(ctx, it.Latest, "release")
			if e != nil {
				return nil, e
			}
			b, e := sourcePackage(ctx, file, it.Mod, it.Latest.Version)
			if e != nil {
				return nil, e
			}
			b.bind(it)
			if storage.ValidHash(it.Mod.Source) {
				p.notices = append(p.notices, it.Mod.Name+" · 自定义 · 未经平台审核")
			}
			if old := s.Details[id].Registry; old != nil && it.Registry != nil && it.Latest.Version == s.Components[id].Version {
				p.notices = append(p.notices, fmt.Sprintf("%s 修订更新 SHA256：%s → %s", it.Mod.Name, old.SHA256, it.Registry.SHA256))
			}
			packages = append(packages, b)
		}
	}
	return p, p.installPackages(packages, action == repair)
}

func (n *network) ensureDFL(ctx context.Context, p *plan, d loader, action string, ids []string) error {
	s := p.old
	if d.API != 2 {
		return errors.New("DFL 清单不可用")
	}
	if s.Revision == 0 || slices.Contains(ids, kinds.DFL) || action == install && d.hasUpdate(s.Revision) {
		if s.Revision > 0 {
			if e := checkPlugins(s); e != nil {
				return e
			}
		}
		data, e := n.core(ctx, d)
		if e != nil {
			return e
		}
		return p.loader(d, data, action == repair)
	}
	return s.checkCore(kinds.DFL)
}
