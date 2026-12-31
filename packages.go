package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var seVersion = regexp.MustCompile(`(?m)^const\s+SE_VERSION\s*:?=\s*"([^"]+)"`)

func readPackages(ctx context.Context, src string) ([]bundle, error) {
	st, e := os.Lstat(src)
	if e != nil {
		return nil, e
	}
	var tree fs.FS
	if st.IsDir() {
		if _, e = checked(filepath.Dir(src), filepath.Base(src)); e != nil {
			return nil, e
		}
		tree = os.DirFS(src)
	} else {
		if !st.Mode().IsRegular() {
			return nil, errors.New("请选择 ZIP 或本地目录")
		}
		z, e := zip.OpenReader(src)
		if e != nil {
			return nil, e
		}
		defer z.Close()
		if len(z.File) > 4096 {
			return nil, errors.New("ZIP 项数过多")
		}
		seen := map[string]bool{}
		for _, f := range z.File {
			p := strings.TrimSuffix(f.Name, "/")
			key := strings.ToLower(p)
			if !safePath(p) || seen[key] || (!f.Mode().IsRegular() && !f.Mode().IsDir()) {
				return nil, fmt.Errorf("不安全的 ZIP 路径：%q", p)
			}
			seen[key] = true
		}
		tree = &z.Reader
	}
	files := map[string][]byte{}
	var manifests, cores, loaders []string
	left := int64(256 << 20)
	count := 0
	e = fs.WalkDir(tree, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		count++
		if count > 4096 || !safePath(p) || d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("文件过多或路径不安全：%s", p)
		}
		if st.IsDir() {
			if _, err := checked(src, p); err != nil {
				return err
			}
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("不是常规文件：%s", p)
		}
		f, err := tree.Open(p)
		if err != nil {
			return err
		}
		b, err := readLimit(f, min(left, limit))
		f.Close()
		if err != nil {
			return fmt.Errorf("%s：%w", p, err)
		}
		left -= int64(len(b))
		files[p] = b
		switch path.Base(p) {
		case seDLL:
			cores = append(cores, strings.TrimSuffix(p, seDLL))
		case standalone[zhID].loader, standalone[trainerID].loader:
			loaders = append(loaders, p)
		case "mod.json", "plugin.json":
			manifests = append(manifests, p)
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	var result []bundle
	for _, name := range loaders {
		for id, spec := range standalone {
			if path.Base(name) != spec.loader {
				continue
			}
			base := strings.TrimSuffix(name, spec.loader)
			if _, ok := files[base+spec.dir+"/"+spec.entry]; !ok {
				continue
			}
			b, err := standalonePackage(id, base, files)
			if err != nil {
				return nil, err
			}
			result = append(result, b)
		}
	}
	for _, base := range cores {
		core := bundle{id: seCore, component: component{Name: "DefiladeSE", Source: localSource}, files: map[string][]byte{}}
		for p, data := range files {
			if rel, ok := strings.CutPrefix(p, base); ok && allowed(seCore, rel) {
				core.files[rel] = data
			}
		}
		match := seVersion.FindSubmatch(core.files[seDir+"core/DefiladeSE.gd"])
		if len(match) != 2 || !validTag("v"+string(match[1])) || !bytes.HasPrefix(core.files[seDLL], []byte("MZ")) || len(core.files[seDir+"core/DefiladeAPI.gd"]) == 0 || len(core.files[seDir+"ui/ModMenu.gd"]) == 0 {
			return nil, errors.New("DefiladeSE 安装包不完整或版本无效")
		}
		core.Version = "v" + string(match[1])
		result = append(result, core)
	}
	for _, name := range manifests {
		base := strings.TrimSuffix(name, path.Base(name))
		if slices.ContainsFunc(cores, func(root string) bool { return base == root+"mods/example_tactical_tweaks/" }) {
			continue
		}
		b, e := parsePlugin(name, base, files)
		if e != nil {
			return nil, e
		}
		result = append(result, b)
	}
	if len(result) == 0 {
		return nil, errors.New("未发现完整的汉化、单人训练器、DefiladeSE 或插件安装包")
	}
	return result, nil
}

type pluginManifest struct {
	ID, Name, Version, Author, Description, Patches string
	API                                             int
	Entry                                           *string
	Packs, Depends                                  []string
}

func decodeManifest(data []byte, base string, se bool) (pluginManifest, error) {
	var m pluginManifest
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &m); err != nil {
		return m, err
	}
	if se && m.Version == "" {
		m.Version = "0.1.0"
	}
	if se && m.ID == "" {
		m.ID = path.Base(base)
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	return m, nil
}

func parsePlugin(name, base string, files map[string][]byte) (bundle, error) {
	var b bundle
	se := path.Base(name) == "mod.json"
	m, err := decodeManifest(files[name], base, se)
	if err != nil {
		return b, fmt.Errorf("清单无效：%s", name)
	}
	b.component = component{m.Name, localSource, "v" + strings.TrimPrefix(m.Version, "v")}
	b.details = modDetails{Author: m.Author, Description: m.Description}
	if !validTag(b.Version) {
		return b, fmt.Errorf("版本无效：%s", name)
	}
	b.id = m.ID
	if se {
		if !validSEID(m.ID) {
			return b, fmt.Errorf("DefiladeSE ID 无效：%s", name)
		}
		b.id = seCore + m.ID
		b.details.Depends = m.Depends
		entry := "main.gd"
		if m.Entry != nil {
			entry = *m.Entry
		}
		refs := slices.Clone(m.Packs)
		if m.Patches != "" {
			refs = append(refs, m.Patches)
		}
		if entry != "" && (m.Entry != nil || len(refs) == 0 || files[base+entry] != nil) {
			refs = append(refs, entry)
		}
		if len(refs) == 0 {
			return b, fmt.Errorf("%s 未声明入口或资源", m.ID)
		}
		for _, ref := range refs {
			if !safePath(ref) || len(files[base+ref]) == 0 || protectedSE(pluginDir(b.id)+"/"+ref) {
				return b, fmt.Errorf("%s 入口或资源无效：%s", m.ID, ref)
			}
		}
	} else if !validID(m.ID) || m.API != 2 || len(files[base+"main.gd"]) == 0 {
		return b, fmt.Errorf("DFL API 或入口无效：%s", name)
	}
	prefix := pluginDir(b.id) + "/"
	b.canonical = base == prefix
	b.files = map[string][]byte{}
	for p, data := range files {
		if rel, ok := strings.CutPrefix(p, base); ok && allowed(b.id, prefix+rel) && (!se || !protectedSE(prefix+rel)) {
			b.files[prefix+rel] = data
		}
	}
	if !se {
		for _, extra := range []string{teamsConfig, report} {
			if !allowed(b.id, extra) {
				continue
			}
			src := strings.TrimSuffix(base, prefix) + extra
			if len(files[src]) == 0 {
				return b, fmt.Errorf("缺少插件附带文件：%s", extra)
			}
			b.files[extra] = files[src]
		}
	}
	return b, nil
}

func communityPackage(file string) error {
	z, e := zip.OpenReader(file)
	if e != nil {
		return e
	}
	defer z.Close()
	manifests := 0
	for _, f := range z.File {
		name := strings.ToLower(f.Name)
		if f.Flags&1 != 0 || f.UncompressedSize64 > limit || f.UncompressedSize64 > 100*f.CompressedSize64 {
			return errors.New("社区 ZIP 加密或解压比例异常")
		}
		switch path.Ext(name) {
		case ".exe", ".dll", ".gdextension", ".so", ".dylib":
			return errors.New("社区包禁止原生扩展")
		}
		if path.Base(name) == "plugin.json" || path.Base(name) == "mod.json" {
			manifests++
		}
	}
	if manifests != 1 {
		return errors.New("社区包必须恰好包含一个插件")
	}
	return nil
}
func sourcePackage(ctx context.Context, file string, m mod, tag string) (bundle, error) {
	if m.Provider == "registry" {
		if e := communityPackage(file); e != nil {
			return bundle{}, e
		}
	}
	bs, e := readPackages(ctx, file)
	if e != nil {
		return bundle{}, e
	}
	for _, b := range bs {
		if b.id == m.ID && b.Version == tag && !isCore(b.id) {
			if framework(m.ID) == coreID {
				// Online DFL releases must keep their published directory layout.
				if !b.canonical {
					return bundle{}, errors.New("DFL 压缩包目录无效")
				}
			}
			b.Name = m.Name
			b.Source = m.Source
			b.details.MinSE = m.MinSE
			return b, nil
		}
	}
	return bundle{}, fmt.Errorf("%s 框架、ID 或版本不匹配", rawID(m.ID))
}
