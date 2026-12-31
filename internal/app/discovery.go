package app

import (
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	plugin "github.com/AsterleedsGuild0/DefiladeBundle/internal/mod"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"os"
	"strings"
)

// Entries remain read-only until adoption has committed their ownership.
type externalMod struct {
	Name, Version string
	modDetails
	root, rel string
}

func readExternal(root, rel string) ([]byte, error) {
	p, e := platform.Checked(root, rel)
	if e != nil {
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return readLimit(f, 1<<20)
}

func findExternal(s state, userRoot string) map[string]externalMod {
	found := map[string]externalMod{}
	if s.Root == "" {
		return found
	}
	for id, spec := range standalone {
		if ext, ok := spec.discover(s, id); ok {
			found[id] = ext
		}
	}
	if _, managed := s.Components[kinds.SE]; !managed {
		if data, e := readExternal(s.Root, seDir+"core/DefiladeSE.gd"); e == nil {
			if version := seVersion.FindSubmatch(data); len(version) == 2 {
				if dllPath, e := platform.Checked(s.Root, seDLL); e == nil {
					if st, e := os.Stat(dllPath); e == nil && st.Mode().IsRegular() {
						found[kinds.SE] = externalMod{Name: "DefiladeSE", Version: "v" + string(version[1])}
					}
				}
			}
		}
	}
	// DefiladeSE checks the game first and permits up to two wrapper folders.
	var scan func(string, string, int)
	scan = func(root, rel string, depth int) {
		dir, e := platform.Checked(root, rel)
		if e != nil {
			return
		}
		entries, e := os.ReadDir(dir)
		if e != nil {
			return
		}
		for _, d := range entries {
			name := d.Name()
			if !d.IsDir() || strings.HasPrefix(name, ".") || name == "DefiladeSE" || name == "dumps" || name == "__MACOSX" {
				continue
			}
			sub := rel + "/" + name
			data, e := readExternal(root, sub+"/mod.json")
			if os.IsNotExist(e) && depth < 2 {
				scan(root, sub, depth+1)
			}
			if e != nil {
				continue
			}
			m, e := plugin.DecodeManifest(data, sub, true)
			if e != nil || !validSEID(m.ID) {
				continue
			}
			id := kinds.SE + m.ID
			if _, managed := s.Components[id]; managed {
				base, rel := s.target(id, pluginDir(id))
				if s.Disabled[id] {
					continue
				}
				manifest := s.Files[pluginDir(id)+"/mod.json"]
				if base != root || rel != sub || manifest.ID != id || manifest.Hash == storage.Digest(data) {
					continue
				}
			}
			if _, exists := found[id]; exists {
				continue
			}
			found[id] = externalMod{Name: m.Name, Version: "v" + strings.TrimPrefix(m.Version, "v"), modDetails: modDetails{Author: m.Author, Description: m.Description, Depends: m.Depends}, root: root, rel: sub}
		}
	}
	scan(s.Root, "mods", 0)
	if userRoot != "" {
		scan(userRoot, "mods", 0)
	}
	return found
}

func (a *desktop) discoverMods() {
	s := a.local
	if a.scanRoot == s.Root && a.scanGeneration == s.Generation && a.scanning {
		return
	}
	if a.scanRoot != s.Root || a.scanGeneration != s.Generation {
		a.manual = nil
	}
	a.scanRoot, a.scanGeneration = s.Root, s.Generation
	loaderInfo := a.dfl
	a.scanning = s.Root != ""
	if !a.scanning {
		return
	}
	go func() {
		found := findExternal(s, platform.UserModRoot(s.Root))
		next, err := adoptSE(s, found)
		for id := range found {
			if _, ok := next.Components[id]; ok {
				delete(found, id)
			}
		}
		var info backupInfo
		if next.Generation != s.Generation {
			info = inspectBackup(next, loaderInfo)
		}
		a.host.Post(func() {
			if a.local.Root != s.Root || a.local.Generation != s.Generation {
				return
			}
			a.scanning = false
			a.manual = found
			if next.Generation != s.Generation {
				a.local = next
				a.scanGeneration = next.Generation
				a.health.Set(info)
				a.record("自动接管", "成功", "已同步本地 MOD 安装记录")
			}
			if err != nil {
				a.record("自动接管", "提示", err.Error())
			}
			a.invalidate()
		})
	}()
}
