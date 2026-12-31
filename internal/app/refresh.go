package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"strings"
	"time"
)

type sourceResult struct {
	source
	err error
}

type refreshScope int

const (
	modsAndLoader refreshScope = iota
	startup
	sourcesOnly
	communityOnly
)

func (a *desktop) refresh()          { a.refreshAll(modsAndLoader) }
func (a *desktop) refreshStartup()   { a.refreshAll(startup) }
func (a *desktop) refreshSources()   { a.run("刷新数据源", a.refreshJob(sourcesOnly)) }
func (a *desktop) refreshCommunity() { a.run("刷新社区目录", a.refreshJob(communityOnly)) }

func (a *desktop) refreshAll(scope refreshScope) {
	if a.busy.Peek() {
		return
	}
	a.discoverMods()
	a.run("正在检查更新", a.refreshJob(scope))
}

// Keep source snapshots separate from release candidates. A periodic registry
// refresh must still detect name collisions without contacting custom sources.
type modDirectory struct {
	rows    map[string]item
	info    map[string]string
	catalog *directory
	custom  map[string]sourceResult
	issues  []string
}

func (n *network) readDirectory(ctx context.Context, previous map[string]sourceResult, scope refreshScope) modDirectory {
	d := modDirectory{rows: builtinItems(), info: map[string]string{}, custom: make(map[string]sourceResult)}
	catalog, err := n.registry(ctx, true)
	d.catalog = catalog
	if err != nil {
		d.issues = append(d.issues, community+"："+err.Error())
		d.info[registrySource] = err.Error()
	}
	if catalog != nil && !n.cfg.RegistryDisabled {
		entries, _ := catalog.rows() // verified before acceptance, including offline caches
		d.info[registrySource] = fmt.Sprintf("r%d · %d 个 MOD", catalog.Revision, len(entries))
		if err != nil {
			d.info[registrySource] += " · 离线缓存，仅供浏览"
		}
		for id, it := range entries {
			if err != nil {
				it.Err = "社区缓存仅供浏览：" + err.Error()
			}
			d.rows[id] = it
		}
	}
	canonical := make(map[string]string, len(d.rows))
	origins := map[string]string{}
	for id, it := range d.rows {
		canonical[strings.ToLower(id)] = id
		if it.Registry != nil {
			origins[id] = registrySource
		}
	}
	for _, address := range n.cfg.Sources {
		if !address.Trusted() || ctx.Err() != nil {
			continue
		}
		s, ok := previous[address.Address]
		if scope != communityOnly {
			s.source, s.err = n.source(ctx, address.Address)
		} else if !ok {
			continue
		}
		d.custom[address.Address] = s
		if s.err != nil {
			if scope != communityOnly {
				d.issues = append(d.issues, s.err.Error())
			}
			d.info[address.Address] = "连接失败：" + s.err.Error()
			continue
		}
		if address.Name != "" {
			s.Name = address.Name
		}
		d.info[address.Address] = s.summary() + "  ·  已连接"
		for _, m := range s.Mods {
			key := strings.ToLower(m.ID)
			if id, exists := canonical[key]; exists {
				old := d.rows[id]
				old.Conflict = true
				old.Err = "来源冲突：" + old.Origin + " / " + s.Name
				for _, k := range []string{origins[id], address.Address} {
					if k != "" {
						d.info[k] += " · 冲突 " + m.ID + "（" + old.Origin + " / " + s.Name + "）"
					}
				}
				d.rows[id] = old
				continue
			}
			canonical[key], origins[m.ID] = m.ID, address.Address
			d.rows[m.ID] = item{Mod: m, Origin: s.Name}
		}
	}
	return d
}

func (a *desktop) refreshJob(scope refreshScope) job {
	local, previous, sources := a.local, a.items, a.customSources
	lastCatalog, lastStatus := a.catalog, a.sourceInfo[registrySource]
	return func(ctx context.Context, n *network) (func(), string, error) {
		d := n.readDirectory(ctx, sources, scope)
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if scope == communityOnly && lastCatalog != nil && d.catalog != nil && lastCatalog.Revision == d.catalog.Revision && lastStatus == d.info[registrySource] && len(d.issues) == 0 {
			return nil, "社区目录已是最新", nil
		}
		applyDirectory := func() {
			a.items, a.catalog, a.sourceInfo, a.customSources = d.rows, d.catalog, d.info, d.custom
			a.invalidate()
		}
		if scope == sourcesOnly || scope == communityOnly {
			for id, it := range d.rows {
				if it.Registry != nil || it.Err != "" {
					continue
				}
				if old := previous[id]; old.Mod == it.Mod && !old.Conflict {
					it.Latest, it.Err = old.Latest, old.Err
				} else if it.Mod.Provider == "https" {
					// Static sources already supply the version and digest in the index.
					it.Latest, _ = n.latest(ctx, it.Mod)
				}
				d.rows[id] = it
			}
			msg := "数据源已刷新"
			if scope == communityOnly {
				msg = "社区目录已刷新"
			}
			return applyDirectory, withNotices(msg, n, d.issues), nil
		}
		loader, err := n.loader(ctx)
		if err != nil {
			d.issues = append(d.issues, err.Error())
		}
		checkManager := scope == startup && stableManager(version)
		var update candidate
		if checkManager {
			update, err = n.latest(ctx, managerMod)
			if err != nil {
				update = candidate{}
				if !isQuotaError(err) {
					d.issues = append(d.issues, "管理器："+err.Error())
				}
			}
		}
		issues, err := n.checkMods(ctx, d.rows, func(id string) bool { _, ok := local.Components[id]; return ok })
		if err != nil {
			return nil, "", err
		}
		msg := "检查完成 · " + time.Now().Format("15:04")
		if loader.hasUpdate(local.Revision) {
			msg = fmt.Sprintf("DFL 可更新至 r%d · %s", loader.Revision, msg)
		}
		if update.managerUpdate() {
			msg = "管理器可更新至 " + update.Version + " · " + msg
		}
		return func() {
			a.dfl = loader
			if checkManager {
				a.update = update
			}
			applyDirectory()
		}, withNotices(msg, n, append(d.issues, issues...)), nil
	}
}

func isQuotaError(err error) bool {
	var q *quotaError
	return errors.As(err, &q)
}

func withNotices(msg string, n *network, issues []string) string {
	if all := append(n.notices(), issues...); len(all) != 0 {
		return msg + "；" + strings.Join(all, "；")
	}
	return msg
}

func (a *desktop) checkManager() { a.run("检查管理器新版", a.managerJob) }

func (a *desktop) managerJob(ctx context.Context, n *network) (func(), string, error) {
	u, err := n.latest(ctx, managerMod)
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	apply := func() {
		a.update = u
		a.managerRevision.Set(a.managerRevision.Peek() + 1)
	}
	if err != nil {
		u = candidate{}
		return apply, "", err
	}
	msg := "管理器已是最新正式版 · " + version
	switch {
	case !stableManager(version):
		msg = "最新正式版 " + u.Version + " · 开发版仅对照版本，不会自动替换"
	case u.managerUpdate():
		msg = "管理器可更新至 " + u.Version
	case version != u.Version:
		msg = "当前管理器 " + version + " · 最新正式版 " + u.Version
	}
	return apply, withNotices(msg, n, nil), nil
}

func (a *desktop) checkMod(id string) {
	it := a.items[id]
	if it.Conflict {
		a.record("检查 MOD 更新", "提示", it.Err+"，请先处理数据源冲突")
		return
	}
	a.run("检查 "+it.Mod.Name, a.modJob(it))
}

func (a *desktop) modJob(it item) job {
	id := it.Mod.ID
	local := a.local
	return func(ctx context.Context, n *network) (func(), string, error) {
		next, err := n.checkOne(ctx, it)
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		apply := func() {
			a.items[id] = next
			if n.catalog != nil {
				a.catalog = n.catalog
			}
			// The timer rebuilds the directory from these source snapshots. Keep
			// the refreshed entry, without adopting changes to unrelated entries.
			if err == nil && next.Mod != it.Mod {
				for addr, s := range a.customSources {
					if storage.Digest([]byte(addr)) != next.Mod.Source {
						continue
					}
					for i, m := range s.Mods {
						if m.ID == id {
							s.Mods[i] = next.Mod
							break
						}
					}
					break
				}
			}
			a.revision.Set(a.revision.Peek() + 1)
		}
		if err != nil {
			next = it
			next.Err, next.Latest = err.Error(), candidate{}
			return apply, "", err
		}
		msg := next.Mod.Name + " · 最新版本 " + next.Latest.Version
		if c, ok := local.Components[id]; ok && next.upgrade(c, local.Details[id]) {
			msg = next.Mod.Name + " 可更新至 " + next.Latest.Version
		}
		return apply, withNotices(msg, n, nil), nil
	}
}

func (n *network) checkOne(ctx context.Context, it item) (item, error) {
	if it.Conflict {
		return it, errors.New(it.Err)
	}
	if it.Registry != nil {
		if n.cfg.RegistryDisabled {
			return it, errors.New("社区源已停用")
		}
		d, err := n.registry(ctx, true)
		if err != nil {
			return it, err
		}
		if d == nil {
			return it, invalidCatalog
		}
		rows, err := d.rows()
		if err != nil {
			return it, err
		}
		next := rows[it.Mod.ID]
		if next.Registry == nil || next.Registry.ModID != it.Registry.ModID {
			return it, errors.New("社区条目已变更，请刷新数据源")
		}
		if next.Err != "" {
			return it, errors.New(next.Err)
		}
		return next, nil
	}
	if storage.ValidHash(it.Mod.Source) {
		m, err := n.sourceMod(ctx, it.Mod)
		if err != nil {
			return it, err
		}
		it.Mod = m
	}
	if it.Mod.Provider != "github" && it.Mod.Provider != "https" {
		return it, errors.New("此 MOD 不支持在线检查")
	}
	latest, err := n.latest(ctx, it.Mod)
	it.Latest, it.Err = latest, ""
	return it, err
}

func (n *network) sourceMod(ctx context.Context, m mod) (mod, error) {
	for _, endpoint := range n.cfg.Sources {
		if !endpoint.Trusted() || storage.Digest([]byte(endpoint.Address)) != m.Source {
			continue
		}
		s, err := n.source(ctx, endpoint.Address)
		if err != nil {
			return mod{}, err
		}
		for _, candidate := range s.Mods {
			if candidate.ID == m.ID {
				return candidate, nil
			}
		}
		break
	}
	return mod{}, errors.New("MOD 已移除或数据源不可用，请刷新数据源")
}
