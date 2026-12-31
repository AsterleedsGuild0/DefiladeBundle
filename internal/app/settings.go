package app

import (
	"context"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
)

func (a *desktop) logs() {
	filter := ui.NewSignal("全部")
	widgets.Row(func() {
		ui.Select(filter, []string{"全部", "成功", "提示", "失败"})
		ui.Spacer()
		a.button("打开日志目录", a.openDataDir)
	})
	ui.Dynamic(func() {
		events := a.activity.Get()
		level := filter.Get()
		count := 0
		for _, v := range events {
			if level != "全部" && v.Level != level {
				continue
			}
			count++
			ui.Column().Style(widgets.Card).Children(func() {
				widgets.Row(func() {
					ui.Text(v.Time).Style(widgets.Muted)
					ui.Text(v.Task).Style(widgets.Strong)
					ui.Spacer()
					switch v.Level {
					case "失败":
						widgets.Badge(v.Level, widgets.Red, widgets.RedTint)
						a.button("复制错误", func() { mygo.Clipboard.WriteText(v.Message) })
					case "成功":
						widgets.Badge(v.Level, widgets.Green, widgets.GreenTint)
					default:
						widgets.Badge(v.Level, widgets.Blue, widgets.BlueTint)
					}
				})
				ui.Text(v.Message).Style(widgets.Muted)
			})
		}
		if count == 0 {
			ui.Text("本次运行暂无匹配记录").Style(widgets.Muted)
		}
	})
}
func (a *desktop) measureCache() {
	go func() {
		var total int64
		dir := filepath.Join(platform.DataDir, "cache")
		filepath.Walk(dir, func(_ string, f os.FileInfo, e error) error {
			if e == nil && f.Mode().IsRegular() {
				total += f.Size()
			}
			return nil
		})
		a.host.Post(func() { a.cacheSize.Set(transport.ByteSize(total)) })
	}()
}
func (a *desktop) openDataDir() {
	if err := os.MkdirAll(platform.DataDir, 0700); err != nil {
		a.notify(err.Error())
		return
	}
	if err := mygo.Shell.OpenPath(platform.DataDir); err != nil {
		a.notify("无法打开数据目录：" + err.Error())
	}
}

func (a *desktop) transferData(importing bool) {
	label := "导出管理器数据"
	if importing {
		label = "导入管理器数据"
	}
	cfg := a.cfg
	a.run(label, func(ctx context.Context, _ *network) (func(), string, error) {
		if !importing {
			dst, e := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: label, DefaultPath: "DefiladeManager-backup.zip"})
			if e != nil || dst == "" {
				return nil, "已取消", e
			}
			if filepath.Ext(dst) == "" {
				dst += ".zip"
			}
			if e = exportData(ctx, dst, cfg); e != nil {
				return nil, "", e
			}
			mygo.Shell.ShowItemInFolder(dst)
			return nil, "已导出设置、安装记录与原件备份", nil
		}
		paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: "选择管理器备份 ZIP"})
		if e != nil || len(paths) == 0 {
			return nil, "已取消", e
		}
		if !a.confirm(label, "只导入自己保存的 ZIP。将替换设置、代理和外部数据源，并核对游戏文件。不会覆盖冲突的安装记录或改写游戏文件。") {
			return nil, "已取消", nil
		}
		c, e := importData(ctx, paths[0], cfg, func(old string) (string, error) {
			paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Directory: true, Title: "选择原游戏的新位置：" + old})
			if e != nil {
				return "", e
			}
			if len(paths) == 0 {
				return "", context.Canceled
			}
			return paths[0], nil
		})
		if e != nil {
			return nil, "", e
		}
		return func() {
			a.cfg = c
			a.probeQuota = ""
			a.theme(c.Theme)
			a.local = empty("")
			a.game.Set(c.Game)
			a.editing.Set(false)
			if root, err := platform.Path(c.Game); err == nil {
				s, err := readState(root)
				if err == nil {
					a.local = s
				} else {
					a.notify(err.Error())
				}
			}
			a.items = builtinItems()
			a.customSources = nil
			a.catalog = nil
			a.sourceInfo = map[string]string{}
			a.invalidate()
			a.inspect()
		}, "导入完成，请到数据源页面刷新数据源", nil
	})
}

func (a *desktop) settingsPage() {
	theme := ui.NewSignal(a.cfg.Theme)
	check := ui.NewSignal(a.cfg.CheckUpdates)
	ui.Column().Style(widgets.Card).Children(func() {
		widgets.Row(func() {
			ui.Text("外观").Style(widgets.Strong)
			ui.Spacer()
			ui.Select(theme, []string{widgets.Follow, "浅色", "深色"})
		})
		widgets.Row(func() {
			label := "启动时检查管理器、DFL 和 MOD 更新"
			if !stableManager(version) {
				label = "启动时检查 DFL 和 MOD 更新"
			}
			ui.Checkbox(check, label)
			ui.Spacer()
			a.button("保存偏好", func() {
				c := a.cfg
				c.Theme = theme.Peek()
				c.CheckUpdates = check.Peek()
				if a.save(c) {
					a.theme(c.Theme)
					a.notify("偏好已保存")
				}
			})
		})
		ui.Text("开启后，每 30 分钟刷新一次已启用的社区目录。").Style(widgets.Muted)
	})
	ui.Column().Style(widgets.Card).Children(func() {
		widgets.Row(func() {
			ui.Column().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text("管理器数据").Style(widgets.Strong)
				ui.Text(platform.DataDir).Style(widgets.Muted, s.SingleLine(true)).Tooltip(platform.DataDir)
			})
			a.button("打开数据目录", a.openDataDir)
		})
		widgets.Row(func() {
			ui.Button("打开游戏备份目录").Disabled(func() bool { return a.busy.Get() || a.local.Root == "" || len(originals(a.local)) == 0 }).OnClick(func() {
				dir, e := platform.Checked(gameStore(a.local.Root), "backups")
				if e == nil {
					e = mygo.Shell.OpenPath(dir)
				}
				if e != nil {
					a.notify(e.Error())
				}
			})
			ui.Spacer()
			a.button("导出管理器数据", func() { a.transferData(false) })
			a.button("导入管理器数据", func() { a.transferData(true) })
		})
	})
	ui.Row().Style(widgets.Card).Children(func() {
		ui.Text("下载缓存").Style(widgets.Strong)
		ui.Text(a.cacheSize).Style(widgets.Muted)
		ui.Spacer()
		a.button("清除下载缓存", func() {
			a.run("清除缓存", func(context.Context, *network) (func(), string, error) {
				return a.measureCache, "缓存已清除", os.RemoveAll(filepath.Join(platform.DataDir, "cache"))
			})
		})
	})
	ui.Column().Style(widgets.Card).Children(func() {
		widgets.Row(func() {
			ui.Image(widgets.Logo).Style(s.Width(46), s.Height(46))
			ui.Text("Defilade MOD Manager").Style(widgets.Strong)
			ui.Text(version).Style(widgets.Muted, s.MinWidth(0), s.Grow(1), s.SingleLine(true)).Tooltip(version)
			a.button("检查新版", a.checkManager)
			a.button("项目主页", func() { mygo.Shell.OpenExternal("https://github.com/" + project) })
		})
		ui.Dynamic(func() {
			a.revision.Get()
			a.managerRevision.Get()
			if !stableManager(version) {
				hint := "当前为非正式构建，只能查看正式版版本号。"
				if stableManager(a.update.Version) {
					hint = "最新正式版：" + a.update.Version + "。当前构建不支持自动更新。"
				}
				ui.Text(hint).Style(widgets.Muted)
			} else if a.update.managerUpdate() {
				a.button("下载 "+a.update.Version, a.askUpdate)
				ui.Text(a.update.Notes)
			}
		})
	})
}
