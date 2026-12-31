package app

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type portableData struct {
	Format   int
	Settings transport.Settings
	Games    []state
}

func portableSources(list []transport.Endpoint) []transport.Endpoint {
	out := append([]transport.Endpoint(nil), list...)
	for i := range out {
		out[i].Consent = ""
		out[i].Disabled = true
	}
	return out
}

func exportData(ctx context.Context, dst string, c transport.Settings) error {
	if !strings.EqualFold(filepath.Ext(dst), ".zip") {
		return errors.New("请保存为 ZIP 文件")
	}
	c.ClearTimings()
	c.Sources = portableSources(c.Sources)
	pack := portableData{Format: 1, Settings: c}
	base, e := platform.Checked(platform.DataDir, "games")
	if e != nil {
		return e
	}
	entries, e := os.ReadDir(base)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(dst), ".dfm-export-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	z := zip.NewWriter(f)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "defilade-") {
			continue
		}
		dir, e := platform.Checked(base, entry.Name())
		if e != nil {
			return e
		}
		if _, e = os.Lstat(filepath.Join(dir, journalFile)); !os.IsNotExist(e) {
			return errors.New("请先恢复未完成的操作")
		}
		src, e := platform.Checked(dir, stateFile)
		if e != nil {
			return e
		}
		var s state
		if e = storage.LoadJSON(src, &s); os.IsNotExist(e) {
			continue
		} else if e != nil {
			return e
		}
		if gameKey(s.Root) != entry.Name() {
			return errors.New("安装记录与备份目录不符")
		}
		if s, e = readState(s.Root); e != nil {
			return e
		}
		pack.Games = append(pack.Games, s)
		for h := range originals(s) {
			if e = ctx.Err(); e != nil {
				return e
			}
			path, e := verifiedAt(dir, h)
			if e != nil {
				return e
			}
			w, e := z.Create(entry.Name() + "/" + blobs + h)
			if e != nil {
				return e
			}
			in, e := os.Open(path)
			if e != nil {
				return e
			}
			_, e = io.Copy(w, in)
			in.Close()
			if e != nil {
				return e
			}
		}
	}
	w, e := z.Create("manager.json")
	if e != nil {
		return e
	}
	if e = json.NewEncoder(w).Encode(pack); e != nil {
		return e
	}
	if e = z.Close(); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	return os.Rename(f.Name(), dst)
}

func importData(ctx context.Context, path string, existing transport.Settings, locate func(string) (string, error)) (transport.Settings, error) {
	z, e := zip.OpenReader(path)
	if e != nil {
		return existing, e
	}
	defer z.Close()
	files := map[string]*zip.File{}
	var total uint64
	for _, f := range z.File {
		if !platform.SafePath(f.Name) || !f.Mode().IsRegular() || files[f.Name] != nil || f.UncompressedSize64 > limit {
			return existing, errors.New("备份条目不合法")
		}
		total += f.UncompressedSize64
		if total > 512<<20 {
			return existing, errors.New("备份过大")
		}
		files[f.Name] = f
	}
	manifest := files["manager.json"]
	if manifest == nil {
		return existing, errors.New("缺少管理器备份清单")
	}
	delete(files, "manager.json")
	stream, e := manifest.Open()
	if e != nil {
		return existing, e
	}
	b, e := readLimit(stream, 16<<20)
	stream.Close()
	if e != nil {
		return existing, e
	}
	var pack portableData
	if json.Unmarshal(b, &pack) != nil || pack.Format != 1 || len(pack.Games) > 128 {
		return existing, errors.New("不支持的管理器备份")
	}
	c := pack.Settings
	c.ClearTimings()
	c.Sources = portableSources(c.Sources)
	normalize(&c)
	c.Token = existing.Token
	if c.SecretKey() == existing.SecretKey() {
		c.Password = existing.Password
	}
	if c.Game != "" && !platform.LocalPath(c.Game) {
		return existing, errors.New("游戏目录必须位于本机")
	}
	client, e := transport.HTTPClient(c)
	if e != nil {
		return existing, e
	}
	client.CloseIdleConnections()
	staged := map[string]string{}
	seen := map[string]bool{}
	for _, s := range pack.Games {
		key := gameKey(s.Root)
		if !platform.LocalPath(s.Root) {
			return existing, errors.New("原游戏目录无效")
		}
		root, err := platform.Path(s.Root)
		if err != nil {
			root, err = locate(s.Root)
			if err != nil {
				return existing, err
			}
			root, err = platform.Path(root)
			if err != nil {
				return existing, err
			}
		}
		if platform.SamePath(s.Root, c.Game) {
			c.Game = root
		}
		s.Root = root
		dst := gameStore(root)
		if seen[dst] || pending(root) {
			return existing, errors.New("重复安装记录或存在未完成操作")
		}
		seen[dst] = true
		if e = platform.CheckClosed(root); e != nil {
			return existing, e
		}
		tmp, err := stageStore(root)
		if err != nil {
			return existing, err
		}
		defer os.RemoveAll(tmp)
		if e = storage.SaveJSON(filepath.Join(tmp, stateFile), s); e != nil {
			return existing, e
		}
		for h := range originals(s) {
			if e = ctx.Err(); e != nil {
				return existing, e
			}
			name := key + "/" + blobs + h
			f := files[name]
			if f == nil || !storage.ValidHash(h) {
				return existing, errors.New("缺少原件或摘要无效")
			}
			delete(files, name)
			in, err := f.Open()
			if err != nil {
				return existing, err
			}
			err = storage.AtomicWrite(filepath.Join(tmp, blobs, h), in)
			in.Close()
			if err != nil {
				return existing, err
			}
		}
		if e = verifyStore(s, tmp); e != nil {
			return existing, e
		}
		if _, e = os.Lstat(dst); os.IsNotExist(e) {
			staged[dst] = tmp
		} else if e != nil {
			return existing, e
		} else if e = verifyStore(s, dst); e != nil {
			return existing, fmt.Errorf("保留现有数据：%w", e)
		}
	}
	if len(files) != 0 {
		return existing, errors.New("备份中存在未知条目")
	}
	if e = ctx.Err(); e != nil {
		return existing, e
	}
	// Never merge or replace a live installation. Roll back only newly published directories.
	var published []string
	for dst, tmp := range staged {
		if e = os.Rename(tmp, dst); e != nil {
			break
		}
		published = append(published, dst)
	}
	if e == nil {
		e = storage.SaveJSON(configFile(), c)
	}
	if e != nil {
		for _, dst := range published {
			e = errors.Join(e, os.Rename(dst, staged[dst]))
		}
		return existing, e
	}
	return c, nil
}
