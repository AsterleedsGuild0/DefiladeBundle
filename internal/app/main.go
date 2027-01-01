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
	"log"
	"os"
	"time"
)

func (a *desktop) view() {
	a.host = ui.Current()
	a.theme(a.cfg.Theme)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(widgets.Canvas), s.Font("Microsoft YaHei UI, Segoe UI"), s.FontSize(14)).Children(func() {
		a.sidebar()
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Padding(22, 26), s.Gap(15)).Children(func() {
			widgets.Row(func() {
				ui.Text(func() string {
					if a.preview.Get() != nil {
						return "确认变更"
					}
					return a.page.Get()
				}).Style(s.FontSize(24), s.FontWeight(s.Bold))
				ui.Spacer()
				ui.Dynamic(func() {
					if a.preview.Get() != nil {
						return
					}
					page := a.page.Get()
					if page == widgets.Pages[0] {
						a.button("导入 ZIP", func() { a.action(localImport) })
						a.button("导入目录", func() { a.action(localImport, "目录") })
					}
					switch page {
					case widgets.Pages[0], widgets.Pages[1]:
						ui.Button("").Label("检查更新").Disabled(a.busy).Style(widgets.Flat).OnClick(a.refresh).Children(func() { widgets.Icon("refresh"); ui.Text("检查更新") })
					case widgets.Pages[3]:
						a.button("刷新数据源", a.refreshSources)
					}
				})
			})
			ui.Dynamic(func() {
				if request := a.preview.Get(); request != nil {
					a.review(request)
					return
				}
				a.revision.Get()
				page := a.page.Get()
				if page == widgets.Pages[0] {
					a.directory()
					a.mods()
					return
				}
				gap := float32(16)
				if page == widgets.Pages[1] {
					gap = 8
				}
				ui.ScrollView().Style(s.Grow(1), s.Gap(gap), s.Width(s.Fill)).Children(func() {
					switch page {
					case widgets.Pages[1]:
						a.loaderPage()
					case widgets.Pages[2]:
						a.cleanup()
					case widgets.Pages[3]:
						a.sources()
					case widgets.Pages[4]:
						a.networkPage()
					case widgets.Pages[5]:
						a.logs()
					case widgets.Pages[6]:
						a.settingsPage()
					}
				})
			})
			ui.Show(func() bool { return a.busy.Get() && a.preview.Get() == nil }, func() { ui.ProgressBar(a.progress).Style(s.Height(5), s.Radius(3)) })
			widgets.Row(func() {
				ui.Text(a.status).Style(widgets.Muted, s.SingleLine(true), s.Grow(1)).Tooltip(func() string { return a.status.Get() })
				ui.Dynamic(func() {
					a.revision.Get()
					if a.busy.Get() {
						if a.preview.Get() == nil {
							ui.Button("取消").OnClick(func() { a.cancel() })
						}
						return
					}
					ui.Text(a.cfg.Mode + "   ·   " + routeName(a.cfg.Strategy)).Style(widgets.Muted)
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
	ui.Column().Style(s.Width(190), s.Height(s.Fill), s.Background(widgets.Rail), s.Padding(24, 14), s.Gap(7)).Children(func() {
		ui.Row().Style(s.Gap(10), s.Padding(0, 6)).Children(func() {
			ui.Image(widgets.Logo).Style(s.Width(44), s.Height(44))
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.Text("Defilade").Style(s.FontSize(19), s.FontWeight(s.Bold))
				ui.Text("MOD Manager").Style(widgets.Muted)
			})
		})
		for i, page := range widgets.Pages {
			if i == 0 || i == 3 {
				section := "游戏管理"
				if i == 3 {
					section = "管理器"
				}
				ui.Text(section).Style(widgets.Muted, s.Padding(16, 11, 4, 11), s.FontSize(12))
			}
			if i == 6 {
				ui.Spacer()
				ui.Divider()
			}
			ui.Button("").Label(page).Style(widgets.Flat, s.Gap(12), s.Height(41), s.Justify(s.Start), s.TextColor(s.Palette.Text), s.Dynamic(func() s.Attr {
				if a.page.Get() == page {
					return s.Of(s.Background(widgets.BlueTint), s.TextColor(widgets.Blue), s.FontWeight(s.Semibold))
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
			}).Children(func() { widgets.Icon(page); ui.Text(page) })
		}
		ui.Dynamic(func() {
			a.revision.Get()
			a.managerRevision.Get()
			if a.preview.Get() == nil && a.update.managerUpdate() {
				ui.PrimaryButton("更新至 " + a.update.Version).Disabled(a.busy).OnClick(a.askUpdate)
			}
			widgets.Row(func() {
				ui.Text(version).Style(widgets.Muted, s.FontSize(11), s.MinWidth(0), s.Grow(1), s.SingleLine(true)).Tooltip(version)
				if a.preview.Get() == nil {
					ui.Button("检查新版").Style(widgets.Flat, s.NoShrink(true), s.Padding(6)).Disabled(a.busy).OnClick(a.checkManager)
				}
			})
		})
	})
}
func (a *desktop) directory() {
	ui.Column().Style(widgets.Card, s.Dynamic(func() s.Attr {
		if a.local.Root != "" && !a.editing.Get() {
			return s.Of(s.Padding(8, 16), s.Gap(6))
		}
		return s.Attr{}
	})).Children(func() {
		widgets.Row(func() {
			widgets.Tile("folder", widgets.Blue, widgets.BlueTint)
			ui.Column().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				title, path := "选择游戏目录", "请选择 Defilade.exe 所在文件夹"
				if a.local.Root != "" {
					title, path = "Defilade", a.local.Root
				}
				ui.Text(title).Style(widgets.Strong)
				ui.Text(path).Style(widgets.Muted, s.SingleLine(true)).Tooltip(path)
			})
			if a.local.Root != "" {
				if a.dfl.hasUpdate(a.local.Revision) {
					label := fmt.Sprintf("DFL 可更新至 r%d", a.dfl.Revision)
					ui.Button(label).Label(label).Style(widgets.Flat, s.NoShrink(true), s.TextColor(widgets.Amber), s.Background(widgets.AmberTint)).OnClick(func() { a.page.Set(widgets.Pages[1]) })
				} else if a.local.Disabled[kinds.DFL] {
					widgets.Badge("DFL 已停用", widgets.Amber, widgets.AmberTint)
				} else if a.local.Revision > 0 {
					widgets.Badge("DFL 已安装", widgets.Green, widgets.GreenTint)
				} else if hasLegacy(a.local.Root) {
					widgets.Badge("旧整合包", widgets.Amber, widgets.AmberTint)
				} else {
					widgets.Badge("DFL 未安装", s.Palette.TextMuted, widgets.Rail)
				}
				if a.local.Disabled[kinds.SE] {
					widgets.Badge("DefiladeSE 已停用", widgets.Amber, widgets.AmberTint)
				} else if a.local.Components[kinds.SE].Version != "" {
					widgets.Badge("DefiladeSE 已安装", widgets.Green, widgets.GreenTint)
				} else if _, ok := a.manual[kinds.SE]; ok {
					widgets.Badge("DefiladeSE 手动安装", widgets.Blue, widgets.BlueTint)
				}
			}
			if a.local.Root != "" {
				ui.Button("更改目录").Style(widgets.Flat).Disabled(a.busy).OnClick(func() { a.editing.Set(!a.editing.Peek()); a.game.Set(a.local.Root) })
				ui.PrimaryButton("启动游戏").Style(s.NoShrink(true)).Tooltip(a.launchHint()).Disabled(a.busy).OnClick(a.launchGame)
			}
		})
		if env := platform.Runtime(a.local.Root); env.Label != "" {
			widgets.Row(func() {
				ui.Text(env.Label).Style(widgets.Muted, s.SingleLine(true), s.Grow(1)).Tooltip(env.Prefix)
				if env.UserData != "" {
					ui.Button("打开用户数据").Style(widgets.Flat).OnClick(func() {
						if e := mygo.Shell.OpenPath(env.UserData); e != nil {
							a.notify(e.Error())
						}
					})
				}
			})
		}
		ui.Show(func() bool { return a.local.Root == "" || a.editing.Get() }, func() {
			widgets.Row(func() {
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

func Run(v, registry, packages, trustRoot string) {
	version, registryURL, packagesURL, registryRootB64 = v, registry, packages, trustRoot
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
		e := storage.LoadJSON(configFile(), &cfg)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			mygo.Dialog.Error("配置文件读取失败", e.Error())
			mygo.App.Quit()
			return
		}
		normalize(&cfg)
		secret, _ := mygo.Secrets.Get(cfg.SecretKey())
		cfg.Password = string(secret)
		secret, _ = mygo.Secrets.Get(tokenKey)
		cfg.Token = string(secret)
		a := newDesktop(cfg)
		a.win = mygo.NewWindow(mygo.WindowOptions{Title: "Defilade MOD Manager", Width: 1200, Height: 800, MinWidth: 940, MinHeight: 640, Content: ui.View(a.view)})
		a.win.SetIcon(widgets.LogoPNG)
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
							if !a.busy.Peek() && a.preview.Peek() == nil && !a.confirmUpdate.Peek() && a.cfg.CheckUpdates && !a.cfg.RegistryDisabled && !pendingGame(a.local) {
								a.refreshCommunity()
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
	for i, page := range widgets.Pages {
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
