package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	plugin "github.com/AsterleedsGuild0/DefiladeBundle/internal/mod"
	"maps"
	"os"
	"strings"
)

const (
	riptideDir     = ".defilade-zh-integration"
	riptideBackup  = riptideDir + "/backup/"
	restoreRiptide = "恢复逆潮安装前的 MOD"
)

type riptideInfo struct {
	version string
	mods    []string
}

// Never use paths supplied in the integration record, including its user-data path.
func inspectRiptide(root string) riptideInfo {
	data, err := readExternal(root, riptideDir+"/state.json")
	var record struct {
		SchemaVersion                     int
		PackageID, PackageVersion, Status string
	}
	if err != nil || json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &record) != nil || record.SchemaVersion != 1 || record.PackageID != "riptide-defilade" || record.Status != "installed" || !validTag("v"+record.PackageVersion) {
		return riptideInfo{}
	}
	info := riptideInfo{version: "v" + record.PackageVersion}
	dir, err := platform.Checked(root, riptideBackup+"mods")
	if err != nil {
		return info
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !validSEID(name) {
			continue
		}
		base := riptideBackup + "mods/" + name
		data, err := readExternal(root, base+"/mod.json")
		if err != nil {
			continue
		}
		m, err := plugin.DecodeManifest(data, base, true)
		if err == nil && m.ID == name && validTag("v"+strings.TrimPrefix(m.Version, "v")) {
			info.mods = append(info.mods, name)
		}
	}
	return info
}

func (p *plan) restoreRiptideMods(ctx context.Context) error {
	info := inspectRiptide(p.old.Root)
	if len(info.mods) == 0 {
		return errors.New("未找到可恢复的逆潮 MOD 备份")
	}
	if err := p.old.checkCore(kinds.SE); err != nil {
		return err
	}
	if p.next.Details == nil {
		p.next.Details = map[string]modDetails{}
	}
	for _, name := range info.mods {
		id := kinds.SE + name
		if p.old.Details[id].Directory != "" {
			return fmt.Errorf("%s 安装位置与备份不一致", name)
		}
		dir, err := platform.Checked(p.old.Root, riptideBackup+pluginDir(id))
		if err != nil {
			return err
		}
		bs, err := readPackages(ctx, dir)
		if err != nil {
			return err
		}
		if len(bs) != 1 || bs[0].id != id {
			return fmt.Errorf("%s 备份内容不匹配", name)
		}
		b := bs[0]
		prefix := pluginDir(id) + "/"
		m, err := plugin.DecodeManifest(b.files[prefix+"mod.json"], name, true)
		if err != nil {
			return err
		}
		maps.DeleteFunc(b.files, func(path string, _ []byte) bool { return !modAsset(strings.TrimPrefix(path, prefix), m) })
		if err := p.put(id, b.component, b.files, false); err != nil {
			return err
		}
		p.next.Details[id] = b.details
	}
	p.notices = append(p.notices, "仅恢复可信的本地 MOD 备份；不替换加载器、存档或个人配置。")
	return p.next.dependencies()
}
