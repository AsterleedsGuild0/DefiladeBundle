package app

import (
	"fmt"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func loaderColors(id string) (s.Color, s.Color) {
	switch id {
	case kinds.SE:
		return widgets.Violet, widgets.PurpleTint
	case kinds.Hid:
		return widgets.Green, widgets.GreenTint
	case kinds.Trainer:
		return widgets.Amber, widgets.AmberTint
	default:
		return widgets.Blue, widgets.BlueTint
	}
}

func (a *desktop) loaderPage() {
	a.directory()
	filter, status := ui.NewSignal(allLoaders), ui.NewSignal("全部状态")
	source := ui.NewSignal(allSources)
	ids := []string{kinds.DFL, kinds.SE, kinds.Hid}
	choices := []string{allLoaders, kinds.Category(kinds.DFL), kinds.Category(kinds.SE), kinds.Category(kinds.Hid)}
	if _, ok := a.local.Components[kinds.Trainer]; ok {
		ids = append(ids, kinds.Trainer)
		choices = append(choices, "单人训练器")
	}
	widgets.Row(func() {
		ui.Text("加载器列表").Style(widgets.Strong)
		ui.Spacer()
		ui.Select(source, []string{allSources, "内置", "第三方"}).Style(s.Width(112))
		ui.Select(filter, choices).Style(s.Width(158))
		ui.Select(status, []string{"全部状态", "已安装", "未安装"}).Style(s.Width(126))
	})
	ui.Dynamic(func() {
		selected, mode := filter.Get(), status.Get()
		origin := source.Get()
		any := false
		for i, id := range ids {
			builtin := id == kinds.DFL || id == kinds.Hid
			if origin != allSources && (origin == "内置") != builtin {
				continue
			}
			c, installed := a.local.Components[id]
			ext, manual := a.manual[id]
			if manual {
				c.Version = ext.Version
				installed = true
			}
			if selected != allLoaders && selected != choices[i+1] || mode == "已安装" && !installed || mode == "未安装" && installed {
				continue
			}
			name := choices[i+1]
			if id == kinds.DFL {
				name = "Defilade Framework Loader"
			}
			a.loaderCard(id, name, c, installed, manual)
			any = true
		}
		if !any {
			ui.Text("没有匹配的加载器").Style(widgets.Muted)
		}
	})
}

func (a *desktop) loaderCard(id, name string, c component, installed, manual bool) {
	blocked := id == kinds.SE && a.local.SENeedsOriginal
	ui.Column().Style(widgets.Card, s.Padding(12, 16)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			fg, bg := loaderColors(id)
			widgets.Tile(widgets.Pages[1], fg, bg)
			ui.Column().Style(s.Gap(5), s.MinWidth(0), s.Grow(1)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(name).Style(widgets.Strong, s.MinWidth(0), s.SingleLine(true)).Tooltip(name)
					if id == kinds.SE || id == kinds.Trainer {
						widgets.Badge("手动导入", widgets.Amber, widgets.AmberTint)
					} else {
						widgets.Badge("内置直装", widgets.Green, widgets.GreenTint)
					}
				})
				ui.Row().Style(s.Gap(6)).Children(func() {
					if !installed {
						widgets.Badge("未安装", s.Palette.TextMuted, widgets.Rail)
						return
					}
					if manual {
						widgets.Badge("已安装", widgets.Green, widgets.GreenTint)
					} else if a.local.Disabled[id] {
						widgets.Badge("已停用", widgets.Amber, widgets.AmberTint)
					} else {
						widgets.Badge("已启用", widgets.Green, widgets.GreenTint)
					}
					widgets.Badge(c.Version, widgets.Blue, widgets.BlueTint)
					if id == kinds.Trainer {
						widgets.Badge("不受管理", widgets.Amber, widgets.AmberTint)
					}
					if manual {
						widgets.Badge("只读", widgets.Amber, widgets.AmberTint)
					}
				})
			})
			if manual {
				return
			}
			if !installed {
				a.loaderInstall(id, c, false)
				return
			}
			label := "停用"
			if a.local.Disabled[id] {
				label = "启用"
			}
			ui.Button(label).Disabled(func() bool { return blocked || a.busy.Get() }).OnClick(func() {
				if !kinds.IsCore(id) {
					a.action(togglePlugin, id)
					return
				}
				var active []string
				for _, k := range []string{kinds.DFL, kinds.SE} {
					if a.local.Components[k].Version != "" && (k == id) == a.local.Disabled[k] {
						active = append(active, k)
					}
				}
				a.action(switchMode, active...)
			})
			a.loaderInstall(id, c, true)
			ui.Button("").Label(name+" 更多操作").Style(widgets.Flat, s.Padding(6)).Disabled(a.busy).Children(func() { widgets.Icon("more") }).Menu(func(m *ui.Menu) {
				if id != kinds.Trainer {
					m.Item("完整性检查").OnClick(func() { a.action("完整性检查", id) })
					m.Item(repair).OnClick(func() { a.action(repair, id) })
				}
				if !blocked {
					m.Item("卸载").OnClick(func() { a.action(uninstall, id) })
				}
			})
		})
		if installed && !manual && blocked {
			ui.Text(errSEBackup.Error()).Style(widgets.Muted)
		}
	})
}

func (a *desktop) loaderInstall(id string, c component, installed bool) {
	var target string
	switch id {
	case kinds.Trainer:
		return
	case kinds.SE:
		// Nexus packages are imported manually; no authoritative latest version is available.
		a.button("获取安装包", func() { mygo.Shell.OpenExternal("https://www.nexusmods.com/defilade/mods/3?tab=files") })
		ui.PrimaryButton("手动安装").Disabled(func() bool { return a.busy.Get() || a.local.Root == "" }).Menu(func(m *ui.Menu) {
			m.Item("导入 ZIP").OnClick(func() { a.action(localImport) })
			m.Item("导入目录").OnClick(func() { a.action(localImport, "目录") })
		})
		return
	case kinds.DFL:
		if installed && !a.dfl.hasUpdate(a.local.Revision) {
			a.button("检查更新", a.refresh)
			return
		}
		target = fmt.Sprintf("r%d", a.dfl.Revision)
	case kinds.Hid:
		it := a.items[id]
		if installed && !it.upgrade(c, a.local.Details[id]) {
			a.button("检查更新", a.refresh)
			return
		}
		target = it.Latest.Version
	}
	label := "安装"
	if installed {
		label = "更新"
	}
	if target != "" {
		label += " " + target
	}
	ui.PrimaryButton(label).Disabled(func() bool {
		return a.busy.Get() || a.local.Root == "" || target == "" || id == kinds.Hid && (a.items[id].Err != "" || a.items[id].Latest.URL == "")
	}).OnClick(func() { a.action(install, id) })
}
