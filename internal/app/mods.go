package app

import (
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"maps"
	"os"
	"slices"
	"strings"
)

const allLoaders = "全部加载器"

var loaderChoices = []string{allLoaders, kinds.Category(kinds.DFL), kinds.Category(kinds.SE), kinds.Category(kinds.Hid), kinds.Category(kinds.Trainer)}

func (a *desktop) mods() {
	rows := maps.Clone(a.items)
	for id, ext := range a.manual {
		if id != kinds.SE && standalone[id].loader == "" {
			rows[id] = item{Mod: mod{ID: id, Name: ext.Name}, Origin: ext.Description}
		}
	}
	for id, c := range a.local.Components {
		if kinds.IsCore(id) || standalone[id].loader != "" {
			continue
		}
		if c.Source == adoptedSource && kinds.IsSE(id) && rows[id].Mod.Name != c.Name {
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
		for _, name := range []string{allLoaders, kinds.Category(id)} {
			counts[name]["全部"]++
			if status[id] != "未安装" {
				counts[name]["已安装"]++
			}
			if status[id] == "可更新" {
				counts[name]["可更新"]++
			}
		}
	}
	widgets.Row(func() {
		for _, tab := range []string{"全部", "已安装", "可更新"} {
			ui.Button(func() string { return fmt.Sprintf("%s  %d", tab, counts[a.loaderFilter.Get()][tab]) }).Style(widgets.Flat, s.TextColor(s.Palette.TextMuted), s.Dynamic(func() s.Attr {
				if a.filter.Get() == tab {
					return s.Of(s.TextColor(widgets.Blue), s.Background(widgets.BlueTint), s.FontWeight(s.Semibold))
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
			if loader != allLoaders && kinds.Category(id) != loader ||
				filter == "已安装" && status[id] == "未安装" ||
				filter == "可更新" && status[id] != "可更新" ||
				q != "" && !strings.Contains(strings.ToLower(it.Mod.Name+kinds.RawID(id)+it.Mod.Author+kinds.Category(id)), q) {
				a.picks[id].Set(false)
				continue
			}
			visible = append(visible, id)
			if _, manual := a.manual[id]; manual {
				readonly++
			} else if id != kinds.Trainer || status[id] != "未安装" {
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
				ui.Text("没有匹配的 MOD").Style(widgets.Muted)
			}
		})
		ui.Divider()
		if len(selectable) == 0 && len(visible) > 0 {
			if readonly > 0 {
				ui.Text("手动安装的 MOD 仅供查看，不参与批量操作。").Style(widgets.Muted)
			} else {
				ui.Text("从作者网盘下载后，导入单人训练器 ZIP。").Style(widgets.Muted)
			}
			return
		}
		widgets.Row(func() {
			ui.Button("全选可见项").Style(widgets.Flat).Disabled(len(selectable) == 0).OnClick(func() {
				all := len(selected()) != len(selectable)
				for _, id := range selectable {
					a.picks[id].Set(all)
				}
			})
			ui.Text(func() string { return fmt.Sprintf("已选 %d / %d", len(selected()), len(selectable)) }).Style(widgets.Muted)
			if readonly > 0 {
				ui.Text(fmt.Sprintf("只读 %d", readonly)).Style(widgets.Muted)
			}
			ui.Spacer()
			disabled := func() bool { return a.busy.Get() || len(selected()) == 0 || a.local.Root == "" }
			ui.Button("卸载所选").Style(s.TextColor(widgets.Red)).Disabled(disabled).OnClick(func() { a.action(uninstall, selected()...) })
			ui.PrimaryButton("安装 / 更新所选").Disabled(func() bool {
				return a.busy.Get() || a.local.Root == "" || !slices.ContainsFunc(selectable, func(id string) bool { return id != kinds.Trainer && a.picks[id].Get() })
			}).OnClick(func() { a.action(install, selected()...) })
		})
	})
}
func (a *desktop) modCard(it item, status string) {
	id := it.Mod.ID
	c, installed := a.local.Components[id]
	ext, manual := a.manual[id]
	desc, author := it.Mod.Description, it.Mod.Author
	fg, bg := widgets.Blue, widgets.BlueTint
	switch id {
	case "dynamic_teams":
		desc = "调整私人房间的队伍人数上限"
	case "defilade_optimizer":
		desc = "调整画质与运行性能"
		fg, bg = widgets.Violet, widgets.PurpleTint
	case "battle_reports":
		desc = "记录战斗数据，查看战报"
		fg, bg = widgets.Green, widgets.GreenTint
	case kinds.Hid:
		desc = "游戏简体中文本地化"
	case kinds.Trainer:
		desc = "单人游戏辅助工具 · 蓝奏云提取码 " + trainerCode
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
			author = meta.Author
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
	if author == "" {
		author = "未知"
	}
	if storage.ValidHash(it.Mod.Source) {
		desc = "自定义 · 未经平台审核 · " + desc
	}
	if it.Registry != nil && !strings.HasPrefix(desc, community) {
		desc = community + " · " + desc
	}
	if installed {
		meta := a.local.Details[id]
		if risk := a.catalog.revoked(meta.PackageHash, meta.Registry); risk != "" {
			desc = risk + " · 请更新或卸载"
		}
	}
	pick := a.picks[id]
	unselectable := manual || id == kinds.Trainer && !installed
	ui.Row().Style(widgets.Card, s.Padding(15, 14), s.Gap(9), s.Align(s.Center), s.Dynamic(func() s.Attr {
		if pick.Get() {
			return s.Of(s.Background(widgets.BlueTint), s.BorderColor(widgets.Blue))
		}
		return s.Attr{}
	})).Children(func() {
		ui.Checkbox(pick, "").Label(it.Mod.Name).Disabled(unselectable)
		if id == kinds.Trainer {
			ui.Box().Style(s.Width(36))
		} else {
			enabled := installed && !a.local.Disabled[id]
			on := ui.NewSignal(enabled)
			ui.Switch(on, "").Label(it.Mod.Name + " 启停").Disabled(func() bool {
				return !installed || manual || a.busy.Get()
			}).OnChange(func() {
				on.Set(enabled)
				a.action(togglePlugin, id)
			})
		}
		widgets.Tile(id, fg, bg)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).OnClick(func() {
			if !unselectable {
				pick.Set(!pick.Peek())
			}
		}).Children(func() {
			ui.Text(it.Mod.Name).Style(widgets.Strong, s.SingleLine(true))
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				fg, bg := loaderColors(kinds.For(id))
				ui.Box().Style(s.Width(94), s.NoShrink(true), s.Background(bg), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Padding(4, 0)).Children(func() {
					ui.Text(kinds.Category(id)).Style(s.FontSize(12), s.TextColor(fg))
				})
				ui.Text("作者："+author).Style(s.Background(widgets.Rail), s.TextColor(s.Palette.TextMuted), s.Radius(7), s.Padding(4, 7), s.MaxWidth(150), s.FontSize(12), s.SingleLine(true)).Tooltip(author)
				ui.Text(desc).Style(widgets.Muted, s.MinWidth(0), s.Grow(1), s.SingleLine(true)).Tooltip(desc)
			})
		})
		ui.Text(v).Style(widgets.Muted, s.MaxLines(2), s.MaxWidth(140))
		if manual {
			widgets.Badge("手动安装", widgets.Blue, widgets.BlueTint)
			ui.Button("打开目录").Disabled(a.busy).OnClick(func() {
				dir, e := platform.Checked(ext.root, ext.rel)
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
			widgets.Badge(status, widgets.Amber, widgets.AmberTint)
		case a.local.Disabled[id]:
			widgets.Badge("已停用", widgets.Amber, widgets.AmberTint)
		case installed && standalone[id].loader != "":
			widgets.Badge("已启用", widgets.Green, widgets.GreenTint)
		case installed:
			widgets.Badge(status, widgets.Green, widgets.GreenTint)
		default:
			widgets.Badge(status, s.Palette.TextMuted, widgets.Rail)
		}
		if id == kinds.Trainer && !installed {
			a.button("获取补丁", a.openTrainer)
			a.button("导入 ZIP", func() { a.action(localImport) })
		} else if status == "已安装" {
			ui.Button("卸载").Style(s.Width(76)).Disabled(a.busy).OnClick(func() { a.action(uninstall, id) })
		} else {
			label := "安装"
			if installed {
				label = "更新"
			}
			ui.PrimaryButton(label).Style(s.Width(76)).Disabled(func() bool { return a.busy.Get() || a.local.Root == "" || v == "" || it.Err != "" }).OnClick(func() { a.action(install, id) })
		}
		ui.Button("").Label(it.Mod.Name+" 更多操作").Style(widgets.Flat, s.Padding(6)).Disabled(a.busy).Children(func() { widgets.Icon("more") }).Menu(func(m *ui.Menu) {
			if id != kinds.Trainer && c.Source != localSource && (it.Registry != nil || it.Mod.Provider == "github" || it.Mod.Provider == "https") {
				m.Item("检查此 MOD 更新").OnClick(func() { a.checkMod(id) })
			}
			if id == "battle_reports" && installed {
				m.Item("打开战报").OnClick(func() {
					p, e := platform.Checked(a.local.Root, report)
					if e == nil {
						e = mygo.Shell.OpenPath(p)
					}
					if e != nil {
						a.notify(e.Error())
					}
				})
			}
			if id == kinds.Trainer {
				m.Item("作者主页").OnClick(func() { mygo.Shell.OpenExternal(it.Mod.Homepage) })
				m.Item("打开蓝奏云").OnClick(a.openTrainer)
				m.Item("复制提取码 " + trainerCode).OnClick(func() { mygo.Clipboard.WriteText(trainerCode) })
				m.Item("导入训练器 ZIP").OnClick(func() { a.action(localImport) })
			}
			if it.Mod.Homepage != "" && id != kinds.Trainer {
				m.Item("模组主页").OnClick(func() { mygo.Shell.OpenExternal(it.Mod.Homepage) })
			}
			if it.Mod.Provider == "github" {
				m.Item("项目与更新记录").OnClick(func() { mygo.Shell.OpenExternal("https://github.com/" + it.Mod.Repo + "/releases") })
			}
			if installed {
				m.Item("打开插件目录").OnClick(func() {
					p, e := platform.Checked(a.local.target(id, pluginDir(id)))
					if e == nil {
						mygo.Shell.OpenPath(p)
					}
				})
				if status == "可更新" {
					m.Item("卸载").OnClick(func() { a.action(uninstall, id) })
				}
			}
			m.Item("复制插件 ID").OnClick(func() { mygo.Clipboard.WriteText(kinds.RawID(id)) })
		})
	})
}
func (a *desktop) openTrainer() {
	if err := mygo.Shell.OpenExternal(trainerDownload); err != nil {
		a.notify(err.Error())
	}
}
