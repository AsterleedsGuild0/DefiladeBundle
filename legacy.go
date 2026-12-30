package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const legacy = ".DefiladeBundle"

func legacyRead(root, key string) ([]byte, error) {
	f, e := checked(root, legacy+"/"+key)
	if e != nil {
		return nil, e
	}
	file, e := os.Open(f)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	return readLimit(file, limit)
}
func (n *network) historic(ctx context.Context, tag string) (map[string][]byte, error) {
	b, e := n.metadata(ctx, "https://api.github.com/repos/"+project+"/releases/tags/"+tag)
	if e != nil {
		return nil, e
	}
	var r release
	if json.Unmarshal(b, &r) != nil || r.Tag != tag {
		return nil, errors.New("旧版发布记录无效")
	}
	a := choose(mod{Repo: project, Archive: "DefiladeBundle-{tag}.zip"}, []release{r})
	file, e := n.download(ctx, a, "release")
	if e != nil {
		return nil, e
	}
	z, e := zip.OpenReader(file)
	if e != nil {
		return nil, e
	}
	defer z.Close()
	out := map[string][]byte{}
	left := int64(limit)
	for _, entry := range z.File {
		if !safePath(entry.Name) || entry.Mode().IsDir() {
			continue
		}
		f, e := entry.Open()
		if e != nil {
			return nil, e
		}
		data, e := readLimit(f, left)
		f.Close()
		if e != nil {
			return nil, e
		}
		left -= int64(len(data))
		out[entry.Name] = data
	}
	return out, nil
}
func (n *network) migration(ctx context.Context, s state, d loader) (*plan, error) {
	if s.Generation != 0 {
		return nil, errors.New("目录已有管理记录")
	}
	root := s.Root
	p := newPlan(s)
	p.next.Migrated = true
	b, e := legacyRead(root, "versions.txt")
	if e != nil {
		return nil, e
	}
	tags := strings.Fields(string(b))
	if len(tags) == 0 {
		return nil, errors.New("旧版备份为空")
	}
	first := map[string]string{}
	added := map[string]string{}
	reportVersion := ""
	existing := map[string]bool{}
	for _, tag := range tags {
		if !validTag(tag) || !strings.HasPrefix(tag, "v1.") {
			return nil, errors.New("未知旧包版本")
		}
		v := tag + "/"
		mods, e := legacyRead(root, v+"mods.txt")
		if e != nil {
			return nil, e
		}
		old, e := legacyRead(root, v+"existing.txt")
		if e != nil {
			return nil, e
		}
		for _, id := range strings.Fields(string(mods)) {
			if !validID(id) {
				return nil, errors.New("旧插件 ID 无效")
			}
			if first[id] == "" {
				first[id] = v
				existing[id] = slices.Contains(strings.Fields(string(old)), id)
			}
		}
		files, e := legacyRead(root, v+"added.txt")
		if e != nil {
			return nil, e
		}
		for line := range strings.Lines(string(files)) {
			a := strings.Fields(line)
			if len(a) != 2 || !validHash(a[0]) || !safePath(a[1]) {
				return nil, errors.New("旧版文件记录无效")
			}
			added["dfl/"+a[1]] = strings.ToLower(a[0])
		}
		if _, e = legacyRead(root, v+"report.txt"); e == nil && reportVersion == "" {
			reportVersion = v
		} else if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		saved, e := legacyRead(root, v+dll)
		if e != nil {
			return nil, e
		}
		if !slices.Contains(d.Originals, digest(saved)) && digest(saved) != d.Files[dll] {
			return nil, errors.New("旧版 DLL 备份不匹配")
		}
	}
	base, e := legacyRead(root, tags[0]+"/"+dll)
	if e != nil {
		return nil, e
	}
	if !slices.Contains(d.Originals, digest(base)) {
		return nil, errors.New("首次安装前已有其他加载器，不能自动接管")
	}
	original := digest(base)
	p.originals[original] = base
	for name, h := range map[string]string{dll: d.Files[dll], backupDLL: original} {
		got, e := current(root, name)
		if e != nil || got != h {
			return nil, fmt.Errorf("旧版 DLL 校验失败：%s", name)
		}
		p.next.Files[name] = owned{ID: coreID, Hash: h}
	}
	p.next.Files[dll] = owned{coreID, d.Files[dll], original}
	p.next.Revision = d.Revision
	p.next.Components[coreID] = component{"DFL", "官方", fmt.Sprintf("r%d", d.Revision)}
	for name, h := range added {
		id := coreID
		if name == teamsConfig {
			id = "dynamic_teams"
		}
		if !allowed(id, name) {
			return nil, fmt.Errorf("未知旧版依赖：%s", name)
		}
		got, e := current(root, name)
		if e != nil {
			return nil, e
		}
		if got == "" {
			continue
		}
		if got != h && name != teamsConfig {
			return nil, fmt.Errorf("旧版依赖已变化：%s", name)
		}
		p.next.Files[name] = owned{ID: id, Hash: h}
	}
	trusted, e := n.historic(ctx, tags[len(tags)-1])
	if e != nil {
		return nil, e
	}
	p.next.Dirs["dfl"] = true
	p.next.Dirs["dfl/plugins"] = true
	for _, m := range official {
		v := first[m.ID]
		if v == "" {
			continue
		}
		prefix := "dfl/plugins/" + m.ID + "/"
		var meta struct {
			ID, Version string
			API         int
		}
		if json.Unmarshal(trusted[prefix+"plugin.json"], &meta) != nil || meta.ID != m.ID || meta.API != 2 {
			return nil, fmt.Errorf("无法验证历史插件 %s", m.ID)
		}
		got, e := current(root, prefix+"plugin.json")
		if e != nil {
			return nil, e
		}
		if got == "" {
			continue
		}
		p.next.Components[m.ID] = component{m.Name, m.Source, "v" + meta.Version}
		if existing[m.ID] {
			return nil, fmt.Errorf("首次安装前已有插件 %s，请先用旧安装器还原以免遗漏原件", m.ID)
		}
		for name, data := range trusted {
			if !strings.HasPrefix(name, prefix) {
				continue
			}
			got, e = current(root, name)
			if e != nil || got != digest(data) {
				return nil, fmt.Errorf("历史文件不匹配：%s", name)
			}
			p.next.Files[name] = owned{ID: m.ID, Hash: got}
			for dir := filepath.ToSlash(filepath.Dir(name)); dir != "dfl/plugins"; dir = filepath.ToSlash(filepath.Dir(dir)) {
				p.next.Dirs[dir] = true
			}
		}
	}
	installed, e := legacyRead(root, "report-installed.txt")
	if e == nil {
		h, err := current(root, report)
		if err != nil || h == "" || h != digest(trusted[report]) || !strings.EqualFold(h, strings.TrimSpace(string(installed))) {
			return nil, errors.New("战报页面已更改")
		}
		f := owned{ID: "battle_reports", Hash: h}
		prior, err := legacyRead(root, reportVersion+"report.txt")
		if err != nil {
			return nil, err
		}
		if want := strings.TrimSpace(string(prior)); want != "-" {
			old, err := legacyRead(root, reportVersion+report)
			if err != nil || !strings.EqualFold(digest(old), want) {
				return nil, errors.New("战报备份已更改")
			}
			f.Original = digest(old)
			p.originals[f.Original] = old
		}
		p.next.Files[report] = f
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	p.kept = append(p.kept, "旧备份 .DefiladeBundle（复核接管后可移出游戏目录）")
	for name := range p.next.Files {
		p.kept = append(p.kept, "接管："+name)
	}
	return p, nil
}
