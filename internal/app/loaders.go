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
	ids := []string{kinds.DFL, kinds.SE, kinds.Hid}
	choices := []string{allLoaders, kinds.Category(kinds.DFL), kinds.Category(kinds.SE), kinds.Category(kinds.Hid)}
	if _, ok := a.local.Components[kinds.Trainer]; ok {
		ids = append(ids, kinds.Trainer)
		choices = append(choices, "单人训练器")
	}
	widgets.Row(func() {
		ui.Text("加载器列表").Style(widgets.Strong)
		ui.Spacer()
		ui.Select(filter, choices).Style(s.Width(158))
		ui.Select(status, []string{"全部状态", "已安装", "未安装"}).Style(s.Width(126))
	})
	ui.Dynamic(func() {
		selected, mode := filter.Get(), status.Get()
		any := false
		for i, id := range ids {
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
	ui.Column().Style(widgets.Card).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			fg, bg := loaderColors(id)
			widgets.Tile(widgets.Pages[1], fg, bg)
			ui.Column().Style(s.Gap(5), s.MinWidth(0), s.Grow(1)).Children(func() {
				ui.Text(name).Style(widgets.Strong, s.SingleLine(true))
				ui.Row().Style(s.Gap(6)).Children(func() {
					if !installed {
						widgets.Badge("未安装", s.Palette.TextMuted, widgets.Rail)
						return
					}
					widgets.Badge("已安装", widgets.Green, widgets.GreenTint)
					widgets.Badge(c.Version, widgets.Blue, widgets.BlueTint)
					if id == kinds.Trainer {
						widgets.Badge("不受管理", widgets.Amber, widgets.AmberTint)
					}
					if manual {
						widgets.Badge("只读", widgets.Amber, widgets.AmberTint)
					}
				})
			})
			if !manual {
				a.loaderInstall(id, c, installed)
			}
		})
		if !installed || manual {
			return
		}
		blocked := id == kinds.SE && a.local.SENeedsOriginal
		widgets.Row(func() {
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
			if id != kinds.Trainer {
				a.button("完整性检查", func() { a.action("完整性检查", id) })
				a.button(repair, func() { a.action(repair, id) })
			}
			ui.Button("卸载").Style(s.TextColor(widgets.Red)).Disabled(func() bool { return blocked || a.busy.Get() }).OnClick(func() { a.action(uninstall, id) })
		})
		if blocked {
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
			return
		}
		target = fmt.Sprintf("r%d", a.dfl.Revision)
	case kinds.Hid:
		it := a.items[id]
		if installed && !it.upgrade(c, a.local.Details[id]) {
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
