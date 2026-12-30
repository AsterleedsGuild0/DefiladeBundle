package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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
func hasLegacy(root string) bool {
	if root == "" {
		return false
	}
	_, e := os.Lstat(filepath.Join(root, legacy, "versions.txt"))
	return !os.IsNotExist(e)
}

func (n *network) exactRelease(ctx context.Context, m mod, tag string) (string, error) {
	if !validTag(tag) {
		return "", errors.New("非法历史版本")
	}
	b, e := n.metadata(ctx, "https://api.github.com/repos/"+m.Repo+"/releases/tags/"+tag)
	if e != nil {
		return "", e
	}
	var r release
	if json.Unmarshal(b, &r) != nil || r.Tag != tag {
		return "", errors.New("旧版发布记录无效")
	}
	c := choose(m, []release{r})
	if !validHash(c.Hash) {
		return "", fmt.Errorf("%s %s 缺少可信附件", m.Name, tag)
	}
	return n.download(ctx, c, "release")
}

func (n *network) historic(ctx context.Context, tag string) (map[string][]byte, error) {
	file, e := n.exactRelease(ctx, mod{Name: "整合包", Repo: project, Archive: "DefiladeBundle-{tag}.zip"}, tag)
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
	p.retire = map[string]string{}
	record := func(key string) ([]byte, error) {
		b, err := legacyRead(root, key)
		if err == nil {
			p.retire[key] = digest(b)
		}
		return b, err
	}
	b, e := record("versions.txt")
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
		mods, e := record(v + "mods.txt")
		if e != nil {
			return nil, e
		}
		old, e := record(v + "existing.txt")
		if e != nil {
			return nil, e
		}
		for _, id := range strings.Fields(string(mods)) {
			if !slices.ContainsFunc(official, func(m mod) bool { return m.ID == id }) {
				return nil, errors.New("旧插件 ID 无效")
			}
			if first[id] == "" {
				first[id] = v
				existing[id] = slices.Contains(strings.Fields(string(old)), id)
			}
		}
		files, e := record(v + "added.txt")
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
		if _, e = record(v + "report.txt"); e == nil && reportVersion == "" {
			reportVersion = v
		} else if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		saved, e := record(v + dll)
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
		if !allowed(id, name) || name == dll || name == backupDLL {
			return nil, fmt.Errorf("未知旧版依赖：%s", name)
		}
		got, e := current(root, name)
		if e != nil {
			return nil, e
		}
		if got == "" {
			if name == teamsConfig || name == marker {
				continue
			}
			return nil, fmt.Errorf("旧版依赖缺失：%s", name)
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
	for name := range d.Files {
		if name == dll {
			continue
		}
		if b, ok := trusted[name]; !ok || digest(b) != added[name] {
			return nil, fmt.Errorf("无法验证旧版核心：%s", name)
		}
	}
	if h := added[marker]; h != "" && h != digest(nil) {
		return nil, errors.New("旧版兼容标记异常")
	}
	p.next.Dirs["dfl"] = true
	p.next.Dirs["dfl/plugins"] = true
	for _, m := range official {
		v := first[m.ID]
		if v == "" {
			continue
		}
		prefix := "dfl/plugins/" + m.ID + "/"
		metaPath, e := checked(root, prefix+"plugin.json")
		if e != nil {
			return nil, e
		}
		var meta struct {
			ID, Version string
			API         int
		}
		if e = loadJSON(metaPath, &meta); os.IsNotExist(e) {
			if _, err := os.Lstat(filepath.Dir(metaPath)); !os.IsNotExist(err) {
				return nil, fmt.Errorf("插件记录不完整：%s", m.Name)
			}
			continue
		}
		tag := "v" + meta.Version
		if e != nil || meta.ID != m.ID || meta.API != 2 || !validTag(tag) {
			return nil, fmt.Errorf("无法识别已安装的 %s", m.Name)
		}
		p.next.Components[m.ID] = component{m.Name, m.Source, tag}
		if existing[m.ID] {
			return nil, fmt.Errorf("首次安装前已有插件 %s，请先用旧安装器还原以免遗漏原件", m.ID)
		}
		files := trusted
		var bundled struct{ Version string }
		if json.Unmarshal(trusted[prefix+"plugin.json"], &bundled) != nil || bundled.Version != meta.Version {
			// Users often replace an individual plugin after installing a bundle.
			file, err := n.exactRelease(ctx, m, tag)
			if err != nil {
				return nil, err
			}
			files, err = extract(file, m, tag)
			if err != nil {
				return nil, err
			}
		}
		for name, data := range files {
			if !strings.HasPrefix(name, prefix) {
				continue
			}
			got, e := current(root, name)
			if e != nil || got != digest(data) {
				return nil, fmt.Errorf("历史文件不匹配：%s", name)
			}
			p.next.Files[name] = owned{ID: m.ID, Hash: got}
			for dir := filepath.ToSlash(filepath.Dir(name)); dir != "dfl/plugins"; dir = filepath.ToSlash(filepath.Dir(dir)) {
				p.next.Dirs[dir] = true
			}
		}
	}
	installed, e := record("report-installed.txt")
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
			old, err := record(reportVersion + report)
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
	return p, nil
}

// Keep the journal until every known legacy record has been retired. No walk,
// recursive delete, or trust in paths supplied by the old installation.
func retireLegacy(s state, records map[string]string) error {
	if !s.Migrated || s.Revision == 0 {
		return errors.New("尚未接管，保留旧备份")
	}
	if e := integrity(s); e != nil {
		return e
	}
	dirs := map[string]bool{legacy: true}
	var names []string
	for k, h := range records {
		dir, leaf, nested := strings.Cut(k, "/")
		if nested {
			if !validTag(dir) || !strings.HasPrefix(dir, "v1.") || !slices.Contains([]string{"mods.txt", "existing.txt", "added.txt", "report.txt", dll, report}, leaf) {
				return errors.New("非法旧版记录")
			}
			dirs[legacy+"/"+dir] = true
		} else if k != "versions.txt" && k != "report-installed.txt" {
			return errors.New("非法旧版路径")
		}
		if !validHash(h) {
			return errors.New("旧版摘要无效")
		}
		got, e := current(s.Root, legacy+"/"+k)
		if e != nil {
			return e
		}
		if got == "" {
			continue
		}
		if got != h {
			return fmt.Errorf("旧文件已变化，保留备份：%s", k)
		}
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		q := legacy + "/" + k
		if got, e := current(s.Root, q); e != nil || got != records[k] {
			return fmt.Errorf("旧文件冲突：%s", k)
		}
		if e := os.Remove(filepath.Join(s.Root, q)); e != nil {
			return e
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		if dir == legacy {
			continue
		}
		if e := removeEmpty(s.Root, dir); e != nil {
			return e
		}
	}
	return removeEmpty(s.Root, legacy)
}

func removeEmpty(root, dir string) error {
	p, e := checked(root, dir)
	if e != nil {
		return e
	}
	items, e := os.ReadDir(p)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if len(items) == 0 {
		return os.Remove(p)
	}
	return nil
}
