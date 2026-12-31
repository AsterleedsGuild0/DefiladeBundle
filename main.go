package main

import (
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

func (a *desktop) view() {
	a.host = ui.Current()
	a.theme(a.cfg.Theme)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(canvas), s.Font("Microsoft YaHei UI, Segoe UI"), s.FontSize(14)).Children(func() {
		a.sidebar()
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Padding(22, 26), s.Gap(15)).Children(func() {
			row(func() {
				ui.Text(func() string {
					if a.preview.Get() != nil {
						return "确认变更"
					}
					return a.page.Get()
				}).Style(s.FontSize(24), s.FontWeight(s.Bold))
				ui.Spacer()
				ui.Show(func() bool { return a.page.Get() == pages[0] && a.preview.Get() == nil }, func() {
					a.button("导入 ZIP", func() { a.action(localImport) })
					a.button("导入目录", func() { a.action(localImport, "目录") })
				})
				ui.Button("").Label("检查更新").Disabled(a.busy).Style(flat).OnClick(a.refresh).Children(func() { icon("refresh"); ui.Text("检查更新") })
			})
			ui.Dynamic(func() {
				if request := a.preview.Get(); request != nil {
					a.review(request)
					return
				}
				a.revision.Get()
				page := a.page.Get()
				if page == pages[0] {
					a.directory()
					a.mods()
					return
				}
				ui.ScrollView().Style(s.Grow(1), s.Gap(16), s.Width(s.Fill)).Children(func() {
					switch page {
					case pages[1]:
						a.loaderPage()
					case pages[2]:
						a.cleanup()
					case pages[3]:
						a.sources()
					case pages[4]:
						a.networkPage()
					case pages[5]:
						a.logs()
					case pages[6]:
						a.settingsPage()
					}
				})
			})
			ui.Show(func() bool { return a.busy.Get() && a.preview.Get() == nil }, func() { ui.ProgressBar(a.progress).Style(s.Height(5), s.Radius(3)) })
			row(func() {
				ui.Text(a.status).Style(muted, s.SingleLine(true), s.Grow(1)).Tooltip(func() string { return a.status.Get() })
				ui.Dynamic(func() {
					a.revision.Get()
					if a.busy.Get() {
						if a.preview.Get() == nil {
							ui.Button("取消").OnClick(func() { a.cancel() })
						}
						return
					}
					ui.Text(a.cfg.Mode + "   ·   " + routeName(a.cfg.Strategy)).Style(muted)
				})
			})
		})
	})
	ui.AlertDialog(a.confirmUpdate, func() string {
		return "更新管理器 · " + version + " → " + a.update.Version
	}, "下载并校验官方安装包后，管理器会自动关闭、替换程序并重启。若新版无法启动，将尝试恢复旧版。\n\n已保存的设置和 MOD 不变。若有未保存的修改，请先取消并保存。",
		ui.AlertButton{Label: "取消"},
		ui.AlertButton{Label: "下载并重启", OnClick: a.downloadUpdate})
}
func (a *desktop) sidebar() {
	ui.Column().Style(s.Width(190), s.Height(s.Fill), s.Background(rail), s.Padding(24, 14), s.Gap(7)).Children(func() {
		ui.Row().Style(s.Gap(10), s.Padding(0, 6)).Children(func() {
			ui.Image(logo).Style(s.Width(44), s.Height(44))
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.Text("Defilade").Style(s.FontSize(19), s.FontWeight(s.Bold))
				ui.Text("MOD Manager").Style(muted)
			})
		})
		for i, page := range pages {
			if i == 0 || i == 3 {
				section := "游戏管理"
				if i == 3 {
					section = "管理器"
				}
				ui.Text(section).Style(muted, s.Padding(16, 11, 4, 11), s.FontSize(12))
			}
			if i == 6 {
				ui.Spacer()
				ui.Divider()
			}
			ui.Button("").Label(page).Style(flat, s.Gap(12), s.Height(41), s.Justify(s.Start), s.TextColor(s.Palette.Text), s.Dynamic(func() s.Attr {
				if a.page.Get() == page {
					return s.Of(s.Background(blueTint), s.TextColor(blue), s.FontWeight(s.Semibold))
				}
				return s.Attr{}
			})).OnClick(func() {
				a.page.Set(page)
				if i == 2 {
					a.inspect()
				}
				if i == 6 {
					a.measureCache()
				}
			}).Children(func() { icon(page); ui.Text(page) })
		}
		ui.Dynamic(func() {
			a.revision.Get()
			if a.update.managerUpdate() {
				ui.PrimaryButton("更新至 " + a.update.Version).Disabled(a.busy).OnClick(a.askUpdate)
			}
		})
		ui.Text(version).Style(muted, s.FontSize(11), s.Padding(0, 11))
	})
}
func (a *desktop) directory() {
	ui.Column().Style(card).Children(func() {
		row(func() {
			tile("folder", blue, blueTint)
			ui.Column().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				title, path := "选择游戏目录", "请选择 Defilade.exe 所在文件夹"
				if a.local.Root != "" {
					title, path = "Defilade", a.local.Root
				}
				ui.Text(title).Style(strong)
				ui.Text(path).Style(muted, s.SingleLine(true)).Tooltip(path)
			})
			if a.local.Root != "" {
				if a.dfl.hasUpdate(a.local.Revision) {
					label := fmt.Sprintf("DFL 可更新至 r%d", a.dfl.Revision)
					ui.Button(label).Label(label).Style(flat, s.NoShrink(true), s.TextColor(amber), s.Background(amberTint)).OnClick(func() { a.page.Set(pages[1]) })
				} else if a.local.Disabled[coreID] {
					badge("DFL 已停用", amber, amberTint)
				} else if a.local.Revision > 0 {
					badge("DFL 已安装", green, greenTint)
				} else if hasLegacy(a.local.Root) {
					badge("旧整合包", amber, amberTint)
				} else {
					badge("DFL 未安装", s.Palette.TextMuted, rail)
				}
				if a.local.Disabled[seCore] {
					badge("DefiladeSE 已停用", amber, amberTint)
				} else if a.local.Components[seCore].Version != "" {
					badge("DefiladeSE 已安装", green, greenTint)
				} else if _, ok := a.manual[seCore]; ok {
					badge("DefiladeSE 手动安装", blue, blueTint)
				}
			}
			if a.local.Root != "" {
				ui.Button("更改目录").Style(flat).Disabled(a.busy).OnClick(func() { a.editing.Set(!a.editing.Peek()); a.game.Set(a.local.Root) })
			}
		})
		if env := gameEnvironment(a.local.Root); env.Label != "" {
			row(func() {
				ui.Text(env.Label).Style(muted, s.SingleLine(true), s.Grow(1)).Tooltip(env.Prefix)
				if env.UserData != "" {
					ui.Button("打开用户数据").Style(flat).OnClick(func() {
						if e := mygo.Shell.OpenPath(env.UserData); e != nil {
							a.notify(e.Error())
						}
					})
				}
			})
		}
		ui.Show(func() bool { return a.local.Root == "" || a.editing.Get() }, func() {
			row(func() {
				ui.TextInput(a.game).ReadOnly(a.busy).Placeholder("输入或粘贴路径").Style(s.Grow(1))
				a.button("浏览", a.pickDir)
				a.button("自动检测", func() { a.scan(false) })
				ui.PrimaryButton("应用").Disabled(a.busy).OnClick(func() { a.selectGame(a.game.Peek(), false) })
			})
			if len(a.games) > 1 {
				for _, p := range a.games {
					a.button(p, func() { a.selectGame(p, false) })
				}
			}
		})
	})
}

const allLoaders = "全部加载器"

var loaderChoices = []string{allLoaders, frameworkName(coreID), frameworkName(seCore), frameworkName(zhID), frameworkName(trainerID)}

func (a *desktop) mods() {
	rows := maps.Clone(a.items)
	for id, ext := range a.manual {
		if id != seCore && standalone[id].loader == "" {
			rows[id] = item{Mod: mod{ID: id, Name: ext.Name}, Origin: ext.Description}
		}
	}
	for id, c := range a.local.Components {
		if isCore(id) || standalone[id].loader != "" {
			continue
		}
		if c.Source == adoptedSource && isSE(id) && rows[id].Mod.Name != c.Name {
			rows[id] = item{Mod: mod{ID: id, Name: c.Name}, Origin: adoptedSource}
			continue
		}
		if c.Source == localSource {
			rows[id] = item{Mod: mod{ID: id, Name: c.Name}, Origin: localSource}
		} else if _, ok := rows[id]; !ok && c.Source == adoptedSource {
			rows[id] = item{Mod: mod{ID: id, Name: c.Name}, Origin: adoptedSource}
		} else if _, ok := rows[id]; !ok {
			rows[id] = item{Mod: mod{ID: id, Name: c.Name}, Origin: "源不可用", Err: "仅可卸载"}
		}
	}
	var ids []string
	for _, m := range builtins {
		ids = append(ids, m.ID)
	}
	for _, id := range slices.Sorted(maps.Keys(rows)) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	counts := map[string]map[string]int{}
	for _, name := range loaderChoices {
		counts[name] = map[string]int{}
	}
	status := map[string]string{}
	for _, id := range ids {
		if a.picks[id] == nil {
			a.picks[id] = ui.NewSignal(false)
		}
		if _, manual := a.manual[id]; manual {
			status[id] = "已安装"
		} else if c, ok := a.local.Components[id]; ok {
			status[id] = "已安装"
			if rows[id].upgrade(c, a.local.Details[id]) {
				status[id] = "可更新"
			}
		} else {
			status[id] = "未安装"
		}
		for _, name := range []string{allLoaders, frameworkName(id)} {
			counts[name]["全部"]++
			if status[id] != "未安装" {
				counts[name]["已安装"]++
			}
			if status[id] == "可更新" {
				counts[name]["可更新"]++
			}
		}
	}
	row(func() {
		for _, tab := range []string{"全部", "已安装", "可更新"} {
			ui.Button(func() string { return fmt.Sprintf("%s  %d", tab, counts[a.loaderFilter.Get()][tab]) }).Style(flat, s.TextColor(s.Palette.TextMuted), s.Dynamic(func() s.Attr {
				if a.filter.Get() == tab {
					return s.Of(s.TextColor(blue), s.Background(blueTint), s.FontWeight(s.Semibold))
				}
				return s.Attr{}
			})).OnClick(func() { a.filter.Set(tab) })
		}
		ui.Spacer()
		ui.Select(a.loaderFilter, loaderChoices).Style(s.Width(158))
		ui.TextInput(a.query).Placeholder("搜索 MOD").Style(s.Width(180))
	})
	ui.Dynamic(func() {
		q, filter, loader := strings.ToLower(a.query.Get()), a.filter.Get(), a.loaderFilter.Get()
		var visible, selectable []string
		readonly := 0
		for _, id := range ids {
			it := rows[id]
			if loader != allLoaders && frameworkName(id) != loader ||
				filter == "已安装" && status[id] == "未安装" ||
				filter == "可更新" && status[id] != "可更新" ||
				q != "" && !strings.Contains(strings.ToLower(it.Mod.Name+rawID(id)+it.Mod.Author+frameworkName(id)), q) {
				a.picks[id].Set(false)
				continue
			}
			visible = append(visible, id)
			if _, manual := a.manual[id]; manual {
				readonly++
			} else if id != trainerID || status[id] != "未安装" {
				selectable = append(selectable, id)
			}
		}
		selected := func() []string {
			var chosen []string
			for _, id := range selectable {
				if a.picks[id].Get() {
					chosen = append(chosen, id)
				}
			}
			return chosen
		}
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(10)).Children(func() {
			for _, id := range visible {
				a.modCard(rows[id], status[id])
			}
			if len(visible) == 0 {
				ui.Text("没有匹配的 MOD").Style(muted)
			}
		})
		ui.Divider()
		if len(selectable) == 0 && len(visible) > 0 {
			if readonly > 0 {
				ui.Text("手动安装的 MOD 仅供查看，不参与批量操作。").Style(muted)
			} else {
				ui.Text("从作者网盘下载后，导入单人训练器 ZIP。").Style(muted)
			}
			return
		}
		row(func() {
			ui.Button("全选可见项").Style(flat).Disabled(len(selectable) == 0).OnClick(func() {
				all := len(selected()) != len(selectable)
				for _, id := range selectable {
					a.picks[id].Set(all)
				}
			})
			ui.Text(func() string { return fmt.Sprintf("已选 %d / %d", len(selected()), len(selectable)) }).Style(muted)
			if readonly > 0 {
				ui.Text(fmt.Sprintf("只读 %d", readonly)).Style(muted)
			}
			ui.Spacer()
			disabled := func() bool { return a.busy.Get() || len(selected()) == 0 || a.local.Root == "" }
			ui.Button("卸载所选").Style(s.TextColor(red)).Disabled(disabled).OnClick(func() { a.action(uninstall, selected()...) })
			ui.PrimaryButton("安装 / 更新所选").Disabled(func() bool {
				return a.busy.Get() || a.local.Root == "" || !slices.ContainsFunc(selectable, func(id string) bool { return id != trainerID && a.picks[id].Get() })
			}).OnClick(func() { a.action(install, selected()...) })
		})
	})
}
func (a *desktop) modCard(it item, status string) {
	id := it.Mod.ID
	c, installed := a.local.Components[id]
	ext, manual := a.manual[id]
	desc := it.Origin
	if it.Mod.Description != "" {
		desc += " · " + it.Mod.Description
	}
	if it.Mod.Author != "" {
		desc = it.Mod.Author + " · " + desc
	}
	fg, bg := blue, blueTint
	switch id {
	case "dynamic_teams":
		desc = "调整私人房间的队伍人数上限"
	case "defilade_optimizer":
		desc = "调整画质与运行性能"
		fg, bg = violet, purpleTint
	case "battle_reports":
		desc = "记录战斗数据，查看战报"
		fg, bg = green, greenTint
	}
	if installed || manual {
		meta := a.local.Details[id]
		if manual {
			meta = ext.modDetails
		}
		if meta.Description != "" {
			desc = meta.Description
		}
		if meta.Author != "" {
			desc = meta.Author + " · " + desc
		}
		if len(meta.Depends) > 0 {
			desc = "依赖 " + strings.Join(meta.Depends, ", ") + " · " + desc
		}
	}
	v := it.Latest.Version
	if manual {
		v = ext.Version
	}
	if installed {
		v = c.Version
		if status == "可更新" {
			if v == it.Latest.Version {
				v += " · 修订更新"
			} else {
				v += " → " + it.Latest.Version
			}
		}
	}
	if it.Err != "" {
		desc = it.Err
	}
	if strings.Contains(it.Latest.Version, "-") {
		desc += " · 预发布"
	}
	if installed && c.Source == adoptedSource && desc != adoptedSource {
		desc = adoptedSource + " · " + desc
	}
	if validHash(it.Mod.Source) {
		desc = "自定义 · 未经平台审核 · " + desc
	}
	if it.Registry != nil && !strings.HasPrefix(desc, community) {
		desc = community + " · " + desc
	}
	if spec, ok := standalone[id]; ok {
		desc = it.Mod.Author
		if id == trainerID {
			desc += " · 蓝奏云提取码 " + trainerCode
		}
		if it.Err != "" {
			desc += " · " + it.Err
		}
		if installed && c.Source != "官方" {
			desc += " · " + c.Source
		}
		if manual {
			desc += " · 未接管 " + spec.loader
		} else if a.local.Disabled[id] && status == "可更新" {
			desc += " · 已停用"
		}
	}
	if installed {
		meta := a.local.Details[id]
		if risk := a.catalog.revoked(meta.PackageHash, meta.Registry); risk != "" {
			desc = risk + " · 请更新或卸载"
		}
	}
	desc = frameworkName(id) + " · " + desc
	pick := a.picks[id]
	unselectable := manual || id == trainerID && !installed
	ui.Row().Style(card, s.Padding(15, 14), s.Gap(12), s.Dynamic(func() s.Attr {
		if pick.Get() {
			return s.Of(s.Background(blueTint), s.BorderColor(blue))
		}
		return s.Attr{}
	})).Children(func() {
		ui.Checkbox(pick, "").Label(it.Mod.Name).Disabled(unselectable)
		tile(id, fg, bg)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).OnClick(func() {
			if !unselectable {
				pick.Set(!pick.Peek())
			}
		}).Children(func() {
			ui.Text(it.Mod.Name).Style(strong, s.SingleLine(true))
			ui.Text(desc).Style(muted, s.SingleLine(true)).Tooltip(desc)
		})
		ui.Text(v).Style(muted, s.MaxLines(2), s.MaxWidth(140))
		if manual {
			badge("手动安装", blue, blueTint)
			ui.Button("打开目录").Disabled(a.busy).OnClick(func() {
				dir, e := checked(ext.root, ext.rel)
				if e == nil {
					var st os.FileInfo
					st, e = os.Stat(dir)
					if e == nil && !st.IsDir() {
						e = errors.New("插件目录已变化，请重新检查")
					}
					if e == nil {
						e = mygo.Shell.OpenPath(dir)
					}
				}
				if e != nil {
					a.notify(e.Error())
				}
			})
			return
		}
		switch {
		case status == "可更新":
			badge(status, amber, amberTint)
		case a.local.Disabled[id]:
			badge("已停用", amber, amberTint)
		case installed && standalone[id].loader != "":
			badge("已启用", green, greenTint)
		case installed:
			badge(status, green, greenTint)
		default:
			badge(status, s.Palette.TextMuted, rail)
		}
		if id == trainerID && !installed {
			a.button("获取补丁", a.openTrainer)
			a.button("导入 ZIP", func() { a.action(localImport) })
		} else if installed && standalone[id].loader != "" && status != "可更新" {
			a.standaloneButton(id)
		} else if status == "已安装" {
			ui.Button("卸载").Style(s.Width(76)).Disabled(a.busy).OnClick(func() { a.action(uninstall, id) })
		} else {
			label := "安装"
			if installed {
				label = "更新"
			}
			ui.PrimaryButton(label).Style(s.Width(76)).Disabled(func() bool { return a.busy.Get() || a.local.Root == "" || v == "" || it.Err != "" }).OnClick(func() { a.action(install, id) })
		}
		ui.Button("").Label(it.Mod.Name+" 更多操作").Style(flat, s.Padding(6)).Disabled(a.busy).Children(func() { icon("more") }).Menu(func(m *ui.Menu) {
			if id == "battle_reports" && installed {
				m.Item("打开战报").OnClick(func() {
					p, e := checked(a.local.Root, report)
					if e == nil {
						e = mygo.Shell.OpenPath(p)
					}
					if e != nil {
						a.notify(e.Error())
					}
				})
			}
			if id == trainerID {
				m.Item("作者主页").OnClick(func() { mygo.Shell.OpenExternal(it.Mod.Homepage) })
				m.Item("打开蓝奏云").OnClick(a.openTrainer)
				m.Item("复制提取码 " + trainerCode).OnClick(func() { mygo.Clipboard.WriteText(trainerCode) })
				m.Item("导入训练器 ZIP").OnClick(func() { a.action(localImport) })
			}
			if it.Mod.Homepage != "" && id != trainerID {
				m.Item("模组主页").OnClick(func() { mygo.Shell.OpenExternal(it.Mod.Homepage) })
			}
			if it.Mod.Provider == "github" {
				m.Item("项目与更新记录").OnClick(func() { mygo.Shell.OpenExternal("https://github.com/" + it.Mod.Repo + "/releases") })
			}
			if installed {
				m.Item("打开插件目录").OnClick(func() {
					p, e := checked(a.local.target(id, pluginDir(id)))
					if e == nil {
						mygo.Shell.OpenPath(p)
					}
				})
				if status == "可更新" || standalone[id].loader != "" {
					m.Item("卸载").OnClick(func() { a.action(uninstall, id) })
				}
			}
			m.Item("复制插件 ID").OnClick(func() { mygo.Clipboard.WriteText(rawID(id)) })
		})
	})
}
func (a *desktop) openTrainer() {
	if err := mygo.Shell.OpenExternal(trainerDownload); err != nil {
		a.notify(err.Error())
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == updateHelper {
		if err := applyManagerUpdate(); err != nil {
			logEvent("失败  更新管理器  " + err.Error())
		}
		return
	}
	restarting := len(os.Args) == 5 && os.Args[1] == updateRestart
	if !restarting && managerUpdateInProgress() {
		return
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.WhenReady(func() {
		cfg := defaultSettings()
		e := loadJSON(configFile(), &cfg)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			mygo.Dialog.Error("配置文件读取失败", e.Error())
			mygo.App.Quit()
			return
		}
		normalize(&cfg)
		secret, _ := mygo.Secrets.Get(cfg.secretKey())
		cfg.Password = string(secret)
		secret, _ = mygo.Secrets.Get(tokenKey)
		cfg.Token = string(secret)
		a := newDesktop(cfg)
		a.win = mygo.NewWindow(mygo.WindowOptions{Title: "Defilade MOD Manager", Width: 1080, Height: 750, MinWidth: 940, MinHeight: 640, Content: ui.View(a.view)})
		a.win.SetIcon(logoPNG)
		a.win.OnReadyToShow(func() {
			if len(os.Args) == 2 && os.Args[1] == "--ci-capture" {
				go a.capture()
				return
			}
			a.host.Post(func() {
				if restarting {
					a.managerRestarted()
				} else {
					a.scan(true)
				}
			})
			if registryConfigured() {
				go func() {
					for range time.Tick(30 * time.Minute) {
						a.host.Post(func() {
							if !a.busy.Peek() && !a.confirmUpdate.Peek() && a.cfg.CheckUpdates && !a.cfg.RegistryDisabled && !pendingGame(a.local) {
								a.refresh()
							}
						})
					}
				}()
			}
		})
	})
	if e := mygo.App.Run(); e != nil {
		log.Fatal(e)
	}
}
func (a *desktop) capture() {
	for i, page := range pages {
		a.host.Post(func() { a.page.Set(page) })
		time.Sleep(500 * time.Millisecond)
		png, e := a.win.CapturePage()
		if e != nil {
			log.Fatal(e)
		}
		name := "window.png"
		if i > 0 {
			name = fmt.Sprintf("window.%d.png", i)
		}
		if e = os.WriteFile(name, png, 0600); e != nil {
			log.Fatal(e)
		}
	}
	mygo.App.Quit()
}
