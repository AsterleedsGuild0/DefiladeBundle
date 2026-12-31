package app

import (
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"maps"
	"slices"
	"strings"
)

func (a *desktop) plugins() []string {
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(a.local.Components)) {
		if !kinds.IsCore(id) {
			ids = append(ids, id)
		}
	}
	return ids
}
func (a *desktop) cleanup() {
	if a.local.Root == "" {
		a.directory()
	}
	ids := a.plugins()
	ui.Dynamic(func() {
		h := a.health.Get()
		ui.Column().Style(widgets.Card).Children(func() {
			widgets.Row(func() {
				if h.Ready {
					widgets.Tile("safe", widgets.Green, widgets.GreenTint)
				} else {
					widgets.Tile(widgets.Pages[2], widgets.Amber, widgets.AmberTint)
				}
				ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() { ui.Text(h.Title).Style(widgets.Strong); ui.Text(h.Detail).Style(widgets.Muted) })
				if h.Pending {
					a.button(recoverAction, func() { a.action(recoverAction) })
				} else if h.Legacy {
					a.button("重新接管", a.autoMigrate)
				} else if a.local.Root != "" {
					a.button("重新检查", a.inspect)
				}
			})
			if a.local.Root != "" {
				ui.Text(a.local.Root).Style(widgets.Muted)
				if h.Date != "" {
					ui.Text(fmt.Sprintf("%s    ·    %s    ·    %d 个加载器    ·    %d 个 MOD    ·    %d 个受管文件", h.Date, h.Size, len(a.local.Components)-len(ids), len(ids), len(a.local.Files)))
				}
				widgets.Fold("查看受管文件", func() {
					for _, p := range slices.Sorted(maps.Keys(a.local.Files)) {
						ui.Text(p).Style(widgets.Muted)
					}
				})
			}
		})
		if h.Pending || h.Legacy {
			return
		}
		if r := h.Riptide; r.version != "" {
			ui.Column().Style(widgets.Card).Children(func() {
				widgets.Row(func() {
					ui.Text("逆潮 RIPTIDE · 安装记录 " + r.version).Style(widgets.Strong)
					ui.Spacer()
					a.button("打开整合包备份", func() {
						dir, err := platform.Checked(a.local.Root, riptideDir)
						if err == nil {
							err = mygo.Shell.OpenPath(dir)
						}
						if err != nil {
							a.notify(err.Error())
						}
					})
				})
				if len(r.mods) > 0 {
					widgets.Row(func() {
						ui.Text(strings.Join(r.mods, "、")).Style(widgets.Muted, s.Grow(1), s.SingleLine(true))
						ui.Button(restoreRiptide).Disabled(func() bool { return a.busy.Get() || a.local.Components[kinds.SE].Version == "" }).OnClick(func() { a.action(restoreRiptide) })
					})
				}
			})
		}
		for _, op := range []struct {
			name, desc, key string
			disabled        bool
			args            []string
		}{{removeMods, "独立 MOD 连同专用 DLL 移除，保留 DFL、DefiladeSE 和个人配置。", widgets.Pages[0], len(ids) == 0, ids}, {restore, "移除受管 MOD 和加载器，恢复原版 DLL，保留个人配置。", widgets.Pages[2], !h.Ready, slices.Collect(maps.Keys(a.local.Components))}, {clean, "额外删除受管的多人扩容配置，包括你修改过的内容。", "trash", h.Blocked || len(a.local.Files) == 0, nil}} {
			ui.Row().Style(widgets.Card).Children(func() {
				if op.name == clean {
					widgets.Tile(op.key, widgets.Red, widgets.RedTint)
				} else {
					widgets.Tile(op.key, widgets.Blue, widgets.BlueTint)
				}
				ui.Column().Style(s.Grow(1), s.Gap(5)).Children(func() { ui.Text(op.name).Style(widgets.Strong); ui.Text(op.desc).Style(widgets.Muted) })
				b := ui.Button("查看变更").Disabled(func() bool { return a.busy.Get() || op.disabled }).OnClick(func() { a.action(op.name, op.args...) })
				if op.name == clean {
					b.Style(s.TextColor(widgets.Red))
				}
			})
		}
		ui.Text("以上操作均需确认，不会清理其他注入器、游戏存档或玩家战报。").Style(widgets.Muted)
	})
}
func (a *desktop) review(r *confirmation) {
	ui.ScrollView().Style(s.Grow(1), s.Gap(16)).Children(func() {
		ui.Text(r.title).Style(widgets.Strong)
		ui.Column().Style(widgets.Card).Children(func() {
			ui.Text(r.summary)
			widgets.Fold("查看文件明细", func() { ui.Text(r.detail).Style(widgets.Muted) })
		})
	})
	widgets.Row(func() {
		ui.Spacer()
		ui.Button("取消").OnClick(func() { a.cancel(); a.preview.Set(nil) })
		label := "确认执行"
		if r.danger {
			label = "确认完全清理"
		}
		b := ui.PrimaryButton(label).OnClick(func() {
			a.preview.Set(nil)
			select {
			case r.accept <- struct{}{}:
			default:
			}
		})
		if r.danger {
			b.Style(s.Background(widgets.Red))
		}
	})
}
