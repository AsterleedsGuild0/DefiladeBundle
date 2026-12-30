package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type item struct {
	Mod    mod
	Latest candidate
	Err    string
	Origin string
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
	if after != "" && data == nil && digest(nil) != after {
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
	now, e := current(p.old.Root, name)
	if e != nil {
		return e
	}
	if name == teamsConfig && !configs {
		p.kept = append(p.kept, name)
		return nil
	}
	if now != f.Hash && (now != "" || name == dll) && name != teamsConfig {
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
		now, e := current(p.old.Root, name)
		if e != nil {
			return e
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
		if tracked && now != "" && now != old.Hash && (!fix || name == dll || name == backupDLL) {
			return fmt.Errorf("文件已更改：%s", name)
		}
		if !tracked {
			if now != "" && name != dll && name != report {
				return fmt.Errorf("存在未接管文件：%s", name)
			}
			old = owned{ID: id, Original: now}
		}
		old.Hash = digest(data)
		if e = p.change(name, old, now, old.Hash, data); e != nil {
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
	if digest(files[dll]) != d.Files[dll] {
		return errors.New("加载器摘要错误")
	}
	now, e := current(s.Root, dll)
	if e != nil {
		return e
	}
	var original string
	rebase := s.Revision > 0 && now != s.Files[dll].Hash
	if s.Revision == 0 || rebase {
		if !slices.Contains(d.Originals, now) {
			return errors.New("未知游戏 DLL，未覆盖；请验证游戏或接管旧版")
		}
		if rebase {
			if !fix {
				return errors.New("Steam 已恢复已知原版，请选择修复，重新建立备份基线")
			}
			p.next.Files[dll] = owned{ID: coreID, Hash: now, Original: now}
			p.kept = append(p.kept, "当前 Steam 原版作为新还原基线："+now)
		}
		original = filepath.Join(s.Root, dll)
	} else {
		original, e = verified(s.Root, s.Files[dll].Original)
		if e != nil {
			return e
		}
	}
	b, e := os.ReadFile(original)
	if e != nil {
		return e
	}
	if (s.Revision == 0 || rebase) && digest(b) != now {
		return errors.New("原版已改变")
	}
	files[backupDLL] = b
	if e = p.put(coreID, component{"DFL", "官方", fmt.Sprintf("r%d", d.Revision)}, files, fix); e != nil {
		return e
	}
	if p.next.Files[dll].Original != digest(b) {
		return errors.New("原件校验冲突")
	}
	p.next.Revision = d.Revision
	return nil
}
func checkPlugins(s state) error {
	dir, e := checked(s.Root, "dfl/plugins")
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
		if _, e = checked(s.Root, "dfl/plugins/"+id); e != nil {
			return e
		}
	}
	return nil
}
func (p *plan) drop(ids []string, configs bool) error {
	if slices.Contains(ids, coreID) {
		if e := checkPlugins(p.old); e != nil {
			return e
		}
		for id := range p.old.Components {
			if !slices.Contains(ids, id) {
				return fmt.Errorf("%s 仍依赖 DFL", id)
			}
		}
		p.next.Revision = 0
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
	}
	return nil
}
func integrity(s state) error {
	return integrityAt(s, gameStore(s.Root))
}
func integrityAt(s state, dir string) error {
	for _, f := range s.Files {
		if f.Original != "" {
			if _, e := verifiedAt(dir, f.Original); e != nil {
				return e
			}
		}
	}
	return integrityWithoutBackup(s)
}
func integrityWithoutBackup(s state) error {
	var bad []string
	for name, f := range s.Files {
		h, e := current(s.Root, name)
		if e != nil {
			return e
		}
		if h != f.Hash && name != teamsConfig {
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
	if _, e := gamePath(s.Root); e != nil {
		return nil, e
	}
	if e := gameClosed(s.Root); e != nil {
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
		if action == clean || slices.Contains(ids, coreID) {
			ids = slices.Collect(maps.Keys(s.Components))
			if action == clean {
				for _, f := range s.Files {
					if !slices.Contains(ids, f.ID) {
						ids = append(ids, f.ID)
					}
				}
			}
		}
		return p, p.drop(ids, configs && action == clean)
	}
	if !s.Migrated && hasLegacy(s.Root) {
		return nil, errors.New("检测到旧整合包，请先接管")
	}
	if d.API != 2 {
		return nil, errors.New("DFL 清单不可用")
	}
	if s.Revision == 0 || slices.Contains(ids, coreID) || action == install && d.hasUpdate(s.Revision) {
		if s.Revision > 0 {
			if e := checkPlugins(s); e != nil {
				return nil, e
			}
		}
		data, e := n.core(ctx, d)
		if e != nil {
			return nil, e
		}
		if e = p.loader(d, data, action == repair); e != nil {
			return nil, e
		}
	} else {
		for name, f := range s.Files {
			if f.ID == coreID {
				if h, e := current(s.Root, name); e != nil || h != f.Hash {
					return nil, fmt.Errorf("请先检查 DFL：%s", name)
				}
			}
		}
	}
	for _, id := range ids {
		if id == coreID {
			continue
		}
		it, ok := items[id]
		if !ok || it.Err != "" || it.Latest.URL == "" {
			return nil, fmt.Errorf("%s 暂不可安装：%s", id, it.Err)
		}
		old, installed := s.Components[id]
		if installed && old.Source != it.Mod.Source {
			return nil, fmt.Errorf("%s 来源冲突，请先卸载", id)
		}
		if installed && !newer(it.Latest.Version, old.Version) {
			continue
		}
		file, e := n.download(ctx, it.Latest, "release")
		if e != nil {
			return nil, e
		}
		files, e := extract(file, it.Mod, it.Latest.Version)
		if e != nil {
			return nil, e
		}
		if e = p.put(id, component{it.Mod.Name, it.Mod.Source, it.Latest.Version}, files, false); e != nil {
			return nil, e
		}
	}
	return p, nil
}
