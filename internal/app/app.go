package app

import (
	"context"
	"errors"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"
)

type confirmation struct {
	title, detail, summary string
	danger                 bool
	accept                 chan struct{}
}

type desktop struct {
	win                               *mygo.Window
	host                              *ui.Context
	cfg                               transport.Settings
	local                             state
	items                             map[string]item
	manual                            map[string]externalMod
	scanRoot                          string
	scanGeneration                    uint64
	scanning                          bool
	dfl                               loader
	update                            candidate
	games                             []string
	page, status, query, filter, game *ui.Signal[string]
	loaderFilter                      *ui.Signal[string]
	busy, editing                     *ui.Signal[bool]
	confirmUpdate                     *ui.Signal[bool]
	health                            *ui.Signal[backupInfo]
	activity                          *ui.Signal[[]event]
	sourceInfo                        map[string]string
	probeQuota                        string
	catalog                           *directory
	cacheSize                         *ui.Signal[string]
	progress                          *ui.Signal[float64]
	revision                          *ui.Signal[int]
	picks                             map[string]*ui.Signal[bool]
	cancel                            context.CancelFunc
	preview                           *ui.Signal[*confirmation]
}

func defaultSettings() transport.Settings {
	return transport.Settings{Mode: transport.Direct, Strategy: transport.Only, Theme: widgets.Follow, CheckUpdates: true, TimeoutSeconds: transport.DefaultTimeout}
}
func newDesktop(c transport.Settings) *desktop {
	d, _ := parseLoader(resources.Baseline)
	a := &desktop{cfg: c, dfl: d, items: builtinItems(), local: empty(""), picks: map[string]*ui.Signal[bool]{}, page: ui.NewSignal(widgets.Pages[0]), status: ui.NewSignal("就绪"), game: ui.NewSignal(c.Game), query: ui.NewSignal(""), filter: ui.NewSignal("全部"), busy: ui.NewSignal(false), editing: ui.NewSignal(false), revision: ui.NewSignal(0), progress: ui.NewSignal(-1.0)}
	a.loaderFilter = ui.NewSignal(allLoaders)
	a.health = ui.NewSignalFunc(backupInfo{Title: "尚未选择游戏"}, nil)
	a.activity = ui.NewSignalFunc([]event(nil), nil)
	a.sourceInfo = map[string]string{}
	a.cacheSize = ui.NewSignal("计算中")
	a.preview = ui.NewSignal[*confirmation](nil)
	a.confirmUpdate = ui.NewSignal(false)
	return a
}
func (a *desktop) invalidate() {
	a.picks = map[string]*ui.Signal[bool]{}
	a.revision.Set(a.revision.Peek() + 1)
}
func configFile() string { return filepath.Join(platform.DataDir, "settings.json") }
func (a *desktop) save(c transport.Settings) bool {
	if e := storage.SaveJSON(configFile(), c); e != nil {
		a.status.Set(e.Error())
		return false
	}
	a.cfg = c
	return true
}
func (a *desktop) notify(msg string) {
	if msg == "" {
		return
	}
	a.record("游戏目录", "提示", msg)
}

var privateURL = regexp.MustCompile(`(?i)https?://\S+`)

func logEvent(msg string) {
	msg = privateURL.ReplaceAllString(msg, "[URL]")
	home, _ := os.UserHomeDir()
	for _, s := range []string{home, os.Getenv("USERNAME"), os.Getenv("USER")} {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[用户]")
		}
	}
	if os.MkdirAll(platform.DataDir, 0700) != nil {
		return
	}
	p := filepath.Join(platform.DataDir, "manager.log")
	if st, e := os.Stat(p); e == nil && st.Size() > 1<<20 {
		os.Rename(p, p+".old")
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e == nil {
		fmt.Fprintln(f, time.Now().Format(time.RFC3339), msg)
		f.Close()
	}
}
func (a *desktop) confirm(title, detail string) bool {
	r, e := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Type: mygo.MessageWarning, Message: title, Detail: detail, Buttons: []string{"取消", "确认"}, CancelButton: 0, DefaultButton: 0})
	return e == nil && r.Button == 1
}

type job func(context.Context, *network) (func(), string, error)

func (a *desktop) run(label string, fn job) {
	a.runWith(a.cfg, label, fn)
}
func (a *desktop) runWith(cfg transport.Settings, label string, fn job) {
	if a.busy.Peek() {
		return
	}
	a.busy.Set(true)
	a.progress.Set(-1)
	a.status.Set(label)
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	go func() {
		defer cancel()
		n, e := connect(cfg, func(s string, f float64) { a.host.Post(func() { a.status.Set(s); a.progress.Set(f) }) })
		var apply func()
		msg := ""
		if e == nil {
			apply, msg, e = fn(ctx, n)
			n.client.CloseIdleConnections()
		}
		if e != nil {
			msg = label + "：" + e.Error()
		}
		if errors.Is(e, context.Canceled) {
			msg = "已取消"
		}
		level := "成功"
		if e != nil {
			level = "失败"
		}
		if strings.Contains(msg, "已取消") || strings.Contains(msg, "；") || strings.Contains(msg, "清单：") || strings.Contains(msg, "检查完成 · ") && strings.Count(msg, " · ") > 1 {
			level = "提示"
		}
		a.host.Post(func() {
			a.busy.Set(false)
			a.record(label, level, msg)
			if apply != nil {
				apply()
			}
		})
	}()
}
func (a *desktop) selectGame(root string, restoreOnly bool) {
	p, e := platform.Path(root)
	if e != nil {
		a.notify(e.Error())
		return
	}
	s, e := readState(p)
	if e != nil {
		a.notify(e.Error())
		return
	}
	if !restoreOnly {
		cfg := a.cfg
		cfg.Game = p
		if !a.save(cfg) {
			return
		}
	}
	a.local = s
	a.game.Set(p)
	a.editing.Set(false)
	a.invalidate()
	a.notify("已选择 " + p)
	a.inspect()
	if pending(p) {
		a.page.Set(widgets.Pages[2])
		a.notify("上次操作中断，请先恢复上次操作")
	} else if !restoreOnly && s.Generation == 0 && hasLegacy(p) {
		a.autoMigrate()
	}
}
func (a *desktop) scan(start bool) {
	a.run("检测游戏目录", func(ctx context.Context, n *network) (func(), string, error) {
		games := platform.Detect()
		return func() {
			a.games = games
			a.invalidate()
			switch {
			case start && a.cfg.Game != "":
				a.selectGame(a.cfg.Game, false)
			case len(games) == 1:
				a.selectGame(games[0], false)
			case len(games) == 0:
				a.notify("未检测到游戏，请选择 Defilade.exe 所在目录")
			default:
				a.notify("找到多个安装，请选择游戏目录")
			}
			if start && !a.busy.Peek() && !pendingGame(a.local) && a.cfg.CheckUpdates {
				a.refresh()
			}
		}, "", nil
	})
}
func (a *desktop) refresh() {
	if !a.busy.Peek() {
		a.discoverMods()
	}
	installedDFL := a.local.Revision
	a.run("正在检查更新", func(ctx context.Context, n *network) (func(), string, error) {
		rows := builtinItems()
		info := map[string]string{}
		origins := map[string]string{}
		var issues []string
		catalog, err := n.registry(ctx, true)
		if err != nil {
			issues = append(issues, community+"："+err.Error())
			info[registrySource] = err.Error()
		}
		if catalog != nil && !n.cfg.RegistryDisabled {
			entries, _ := catalog.rows()
			info[registrySource] = fmt.Sprintf("r%d · %d 个 MOD", catalog.Revision, len(entries))
			if err != nil {
				info[registrySource] += " · 离线缓存，仅供浏览"
			}
			for id, it := range entries {
				if err != nil {
					it.Err = "社区缓存仅供浏览：" + err.Error()
				}
				rows[id] = it
			}
		}
		canonical := map[string]string{}
		for id := range rows {
			canonical[strings.ToLower(id)] = id
		}
		for _, address := range n.cfg.Sources {
			if !address.Trusted() {
				continue
			}
			s, e := n.source(ctx, address.Address)
			if e != nil {
				issues = append(issues, e.Error())
				info[address.Address] = "连接失败：" + e.Error()
				continue
			}
			if address.Name != "" {
				s.Name = address.Name
			}
			info[address.Address] = s.summary() + "  ·  已连接"
			for _, m := range s.Mods {
				if id, exists := canonical[strings.ToLower(m.ID)]; exists {
					old := rows[id]
					old.Err = "来源冲突：" + old.Origin + " / " + s.Name
					for _, k := range []string{origins[id], address.Address} {
						if k == "" {
							k = registrySource
						}
						info[k] += " · 冲突 " + m.ID + "（" + old.Origin + " / " + s.Name + "）"
					}
					rows[id] = old
					continue
				}
				canonical[strings.ToLower(m.ID)] = m.ID
				origins[m.ID] = address.Address
				rows[m.ID] = item{Mod: m, Origin: s.Name}
			}
		}
		d, e := n.loader(ctx)
		if e != nil {
			issues = append(issues, e.Error())
		}
		// notices reports the quota once for all repositories.
		report := func(name string, e error) {
			if quota := (*quotaError)(nil); !errors.As(e, &quota) {
				issues = append(issues, name+"："+e.Error())
			}
		}
		var update candidate
		if stableManager(version) {
			update, e = n.latest(ctx, managerMod)
			if e != nil {
				report("管理器", e)
				update = candidate{}
			}
		}
		for id, it := range rows {
			if ctx.Err() != nil {
				return nil, "", ctx.Err()
			}
			if it.Err != "" || it.Registry != nil || it.Mod.Provider == "manual" {
				continue
			}
			n.progress("检查 "+it.Mod.Name, -1)
			it.Latest, e = n.latest(ctx, it.Mod)
			if e != nil {
				it.Err = e.Error()
				report(it.Mod.Name, e)
			}
			rows[id] = it
		}
		issues = append(n.notices(), issues...)
		msg := "检查完成 · " + time.Now().Format("15:04")
		if len(issues) > 0 {
			msg += " · " + strings.Join(issues, "；")
		}
		if d.hasUpdate(installedDFL) {
			msg = fmt.Sprintf("DFL 可更新至 r%d · %s", d.Revision, msg)
		}
		if update.managerUpdate() {
			msg = "管理器可更新至 " + update.Version + " · " + msg
		}
		return func() {
			a.items = rows
			a.catalog = catalog
			a.dfl = d
			a.update = update
			a.sourceInfo = info
			a.invalidate()
		}, msg, nil
	})
}
func (a *desktop) action(action string, ids ...string) {
	if a.scanning && action != recoverAction {
		a.notify("正在扫描已有模组，请稍后操作")
		return
	}
	s, d, rows := a.local, a.dfl, a.items
	if s.Root == "" || s.Root != a.game.Peek() {
		a.notify("请先应用正确的游戏目录")
		return
	}
	a.run(action, func(ctx context.Context, n *network) (func(), string, error) {
		reload := func() {
			next, e := readState(s.Root)
			if e != nil {
				a.local = empty("")
				a.notify(e.Error())
			} else {
				a.local = next
			}
			a.invalidate()
			a.inspect()
		}
		switch action {
		case "完整性检查":
			if len(ids) == 1 {
				s.Files = maps.Clone(s.Files)
				maps.DeleteFunc(s.Files, func(_ string, f owned) bool { return f.ID != ids[0] })
			}
			return nil, "受管文件及原件校验通过", integrity(s)
		case recoverAction:
			e := recoverPlan(s.Root)
			return reload, "事务已恢复", e
		}
		requested := action
		if action == localImport {
			directory := len(ids) > 0 && ids[0] == "目录"
			title := "选择 MOD 或 DefiladeSE 安装包（可多选 ZIP）"
			if directory {
				title = "选择已解压的 MOD 或加载器目录"
			}
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Directory: directory, Multiple: true, Title: title})
			if err != nil || len(paths) == 0 {
				return nil, "已取消", err
			}
			ids = paths
		}
		if action == restore || action == removeMods {
			action = uninstall
		}
		n.associate = func(it item) bool {
			return a.confirm("关联社区更新？", it.Mod.Name+" 与社区发布的安装包完全一致。确认后由社区源提供更新；取消则仅本地安装。")
		}
		p, e := n.build(ctx, s, action, ids, rows, d, action == clean)
		if e != nil {
			return nil, "", e
		}
		if len(p.changes) == 0 && action != migrate && maps.Equal(p.next.Files, s.Files) && maps.Equal(p.next.Components, s.Components) && maps.Equal(p.next.Disabled, s.Disabled) && reflect.DeepEqual(p.next.Details, s.Details) {
			return nil, "无需变更", nil
		}
		if action == togglePlugin {
			if e = p.commit(ctx, n.progress); e != nil {
				return reload, "", e
			}
			label := "已启用"
			if p.next.Disabled[ids[0]] {
				label = "已停用"
			}
			return reload, s.Components[ids[0]].Name + label, nil
		}
		title := requested + " · 确认文件变更"
		if p.next.Revision > s.Revision && action != migrate {
			title += fmt.Sprintf("（含 DFL r%d）", p.next.Revision)
		}
		if action == localImport {
			title += "（仅安装可信来源的代码）"
		}
		request := &confirmation{title: title, detail: p.preview(), summary: p.summary(), danger: action == clean, accept: make(chan struct{}, 1)}
		a.host.Post(func() { a.preview.Set(request); a.status.Set("请核对变更路径") })
		select {
		case <-ctx.Done():
			a.host.Post(func() { a.preview.Set(nil) })
			return nil, "", ctx.Err()
		case <-request.accept:
			a.host.Post(func() { a.preview.Set(nil) })
		}
		if p.catalogRevision != 0 {
			if e = n.checkRevision(ctx, p.catalogRevision); e != nil {
				return nil, "", e
			}
		}
		if e = p.commit(ctx, n.progress); e != nil {
			return reload, "", e
		}
		msg := requested + "完成"
		if len(p.kept) > 0 {
			msg += " · 保留项：" + strings.Join(p.kept, "、")
		}
		return reload, msg, nil
	})
}
func (a *desktop) askUpdate() {
	a.confirmUpdate.Set(true)
}

func (a *desktop) downloadUpdate() {
	u := a.update
	if !u.managerUpdate() {
		return
	}
	a.run("更新管理器", func(ctx context.Context, n *network) (func(), string, error) {
		p, e := n.download(ctx, u, "release")
		if e != nil {
			return nil, "", e
		}
		n.progress("正在校验并准备管理器更新", -1)
		if e = prepareManagerUpdate(ctx, p, u); e != nil {
			return nil, "", e
		}
		return func() {
			a.busy.Set(true)
			mygo.App.Quit()
		}, "校验通过，正在重启管理器", nil
	})
}
func (a *desktop) pickDir() {
	a.run("选择目录", func(ctx context.Context, n *network) (func(), string, error) {
		p, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Directory: true, Title: "选择 Defilade.exe 所在目录"})
		if e != nil || len(p) == 0 {
			return nil, "已取消", e
		}
		return func() { a.selectGame(p[0], false) }, "", nil
	})
}
