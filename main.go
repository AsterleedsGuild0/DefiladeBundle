package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var pages = []string{"MOD 管理", "加载器与依赖", "数据源", "网络设置", "备份与清理", "设置与日志"}
var card = s.Of(s.Background(s.Palette.Surface), s.Padding(14), s.Gap(10), s.Radius(10), s.BorderColor(s.Palette.Border), s.BorderWidth(1))
var muted = s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
var strong = s.Of(s.FontWeight(s.Semibold), s.FontSize(16))

func row(view func())                             { ui.Row().Style(s.Gap(10)).Children(view) }
func (a *desktop) button(label string, fn func()) { ui.Button(label).Disabled(a.busy).OnClick(fn) }
func (a *desktop) view() {
	a.host = ui.Current()
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Font("Microsoft YaHei UI, Segoe UI"), s.FontSize(14)).Children(func() {
		ui.Column().Style(s.Width(180), s.Height(s.Fill), s.Padding(16), s.Gap(10), s.Background(s.Palette.Surface)).Children(func() {
			ui.Text("Defilade").Style(s.FontSize(23), s.FontWeight(s.Bold))
			ui.Text("MOD Manager").Style(muted)
			ui.Divider()
			for _, page := range pages {
				ui.Dynamic(func() {
					if a.page.Get() == page {
						ui.PrimaryButton(page).Disabled(true)
					} else {
						ui.Button(page).OnClick(func() { a.page.Set(page) })
					}
				})
			}
			ui.Spacer()
			ui.Dynamic(func() {
				a.revision.Get()
				if newer(a.update.Version, version) {
					ui.PrimaryButton("更新至 " + a.update.Version).Disabled(a.busy).OnClick(a.downloadUpdate)
				}
			})
			ui.Text(version).Style(muted)
		})
		ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.Padding(22), s.Gap(14)).Children(func() {
			row(func() {
				ui.Text(a.page).Style(s.FontSize(23), s.FontWeight(s.Bold))
				ui.Spacer()
				a.button("检查更新", a.refresh)
			})
			ui.Dynamic(func() {
				page := a.page.Get()
				if preview := a.preview.Get(); preview != nil {
					ui.Text(preview.title).Style(strong)
					ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Padding(12)).Children(func() { ui.Text(preview.detail) })
					ui.PrimaryButton("确认执行").OnClick(func() {
						select {
						case preview.accept <- struct{}{}:
						default:
						}
					})
					return
				}
				a.revision.Get()
				ui.ScrollView().Style(s.Grow(1), s.Gap(14), s.Width(s.Fill)).Children(func() {
					switch page {
					case pages[0]:
						a.directory()
						a.mods()
					case pages[1]:
						a.loaderPage()
					case pages[2]:
						a.endpoints(false)
					case pages[3]:
						a.networkPage()
					case pages[4]:
						a.cleanup()
					case pages[5]:
						a.settingsPage()
					}
				})
			})
			ui.Divider()
			ui.Show(func() bool { return a.busy.Get() && a.preview.Get() == nil }, func() { ui.ProgressBar(a.progress) })
			row(func() {
				ui.Text(a.status).Style(muted, s.Grow(1), s.MaxLines(2))
				ui.Show(a.busy, func() { ui.Button("取消").OnClick(func() { a.cancel() }) })
			})
		})
	})
}
func (a *desktop) directory() {
	ui.Column().Style(card).Children(func() {
		row(func() {
			ui.Text("游戏目录").Style(strong)
			ui.Spacer()
			ui.Text(a.loaderStatus()).Style(muted)
			a.button("自动检测", func() { a.scan(false) })
		})
		row(func() {
			ui.TextInput(a.game).ReadOnly(a.busy).Placeholder("Defilade.exe 所在文件夹").Style(s.Grow(1))
			a.button("浏览", a.pickDir)
			a.button("应用", func() { a.selectGame(a.game.Peek()) })
		})
		if len(a.games) > 1 {
			for _, p := range a.games {
				a.button(p, func() { a.selectGame(p) })
			}
		}
	})
}
func (a *desktop) loaderStatus() string {
	if a.local.Root == "" {
		return "尚未选择游戏"
	}
	if a.local.Revision == 0 {
		return "DFL 未接管或未安装"
	}
	return fmt.Sprintf("DFL  r%d  ·  API 2", a.local.Revision)
}
func (a *desktop) mods() {
	rows := maps.Clone(a.items)
	for id, c := range a.local.Components {
		if _, ok := rows[id]; !ok && id != coreID {
			rows[id] = item{Mod: mod{ID: id, Name: c.Name}, Origin: "源不可用", Err: "仅可卸载"}
		}
	}
	ids := slices.Sorted(maps.Keys(rows))
	for _, id := range ids {
		if a.picks[id] == nil {
			a.picks[id] = ui.NewSignal(false)
		}
	}
	row(func() {
		ui.TextInput(a.query).Placeholder("搜索名称或 ID").Style(s.Grow(1))
		ui.Select(a.filter, []string{"全部", "已安装", "未安装", "可更新"}).Label("筛选")
		a.button("打开战报", func() {
			p, e := checked(a.local.Root, report)
			if e == nil {
				e = mygo.Shell.OpenPath(p)
			}
			if e != nil {
				a.notify("无法打开战报，请先安装战报插件")
			}
		})
	})
	ui.Dynamic(func() {
		q, filter := strings.ToLower(a.query.Get()), a.filter.Get()
		var visible []string
		for _, id := range ids {
			it := rows[id]
			old, ok := a.local.Components[id]
			if !strings.Contains(strings.ToLower(it.Mod.Name+id), q) || filter == "已安装" && !ok || filter == "未安装" && ok || filter == "可更新" && (!ok || !newer(it.Latest.Version, old.Version)) {
				a.picks[id].Set(false)
				continue
			}
			visible = append(visible, id)
		}
		chosen := func() []string {
			var result []string
			for _, id := range visible {
				if a.picks[id].Get() {
					result = append(result, id)
				}
			}
			return result
		}
		disabled := func() bool { return a.busy.Get() || len(chosen()) == 0 }
		row(func() {
			ui.Button("全选可见项").OnClick(func() {
				selectAll := len(chosen()) != len(visible)
				for _, id := range visible {
					a.picks[id].Set(selectAll)
				}
			})
			ui.Text(func() string { return fmt.Sprintf("已选 %d / %d", len(chosen()), len(visible)) }).Style(muted)
			ui.Spacer()
			ui.Button("卸载所选").Disabled(disabled).OnClick(func() { a.action(uninstall, chosen()...) })
			ui.PrimaryButton("安装 / 更新所选").Disabled(disabled).OnClick(func() { a.action(install, chosen()...) })
		})
		for _, id := range visible {
			it := rows[id]
			c, installed := a.local.Components[id]
			v := it.Latest.Version
			status := "未安装"
			label := "安装"
			if installed {
				status = "已安装 " + c.Version
				label = "更新"
				if newer(v, c.Version) {
					status = "可更新 " + c.Version
				}
			}
			if it.Err != "" {
				status = it.Err
			} else if v != "" {
				status += "  ·  最新 " + v
				if strings.Contains(v, "-") {
					status += "（预发布）"
				}
			}
			ui.Row().Style(card).Children(func() {
				ui.Checkbox(a.picks[id], it.Mod.Name).Style(s.Width(140))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() { ui.Text(status); ui.Text(it.Origin+"  /  "+id).Style(muted, s.SingleLine(true)) })
				if installed {
					a.button("卸载", func() { a.action(uninstall, id) })
				}
				if !installed || newer(v, c.Version) {
					ui.Button(label).Disabled(func() bool { return a.busy.Get() || v == "" || it.Err != "" }).OnClick(func() { a.action(install, id) })
				}
			})
		}
		if len(visible) == 0 {
			ui.Text("没有匹配的 MOD").Style(muted)
		}
	})
}
func (a *desktop) loaderPage() {
	ui.Column().Style(card).Children(func() {
		ui.Text(a.loaderStatus()).Style(strong)
		ui.Text(fmt.Sprintf("可用修订 r%d · API %d", a.dfl.Revision, a.dfl.API))
		ui.Text(dll).Style(muted)
		if h := a.local.Files[dll].Original; h != "" {
			ui.Text("原版备份 SHA256：" + h).Style(muted)
		}
		ui.Text("保留 dfl/ANY_VERSION，允许未验证游戏版本加载插件。")
		row(func() {
			ui.PrimaryButton("安装 / 更新 DFL").Disabled(a.busy).OnClick(func() { a.action(install, coreID) })
			a.button("完整性检查", func() { a.action("完整性检查") })
			if a.local.Revision != 0 {
				a.button(repair, func() { a.action(repair, coreID) })
				a.button("卸载 DFL", func() { a.action(uninstall, coreID) })
			}
		})
		for _, id := range slices.Sorted(maps.Keys(a.local.Components)) {
			if id != coreID {
				ui.Text("依赖 DFL：" + a.local.Components[id].Name)
			}
		}
	})
}
func (a *desktop) cleanup() {
	a.directory()
	ui.Column().Style(card).Children(func() {
		ui.Text(fmt.Sprintf("受管文件：%d", len(a.local.Files))).Style(strong)
		ui.Text("仅处理受管文件。未知 DLL、其他注入器、存档与用户战报保留。")
		ui.Checkbox(a.configs, "同时删除管理器创建的多人扩容配置（含用户修改）")
		row(func() {
			for _, op := range []string{migrate, "恢复事务", clean} {
				a.button(op, func() { a.action(op) })
			}
		})
		for _, p := range slices.Sorted(maps.Keys(a.local.Files)) {
			ui.Text(p).Style(muted)
		}
	})
}
func (a *desktop) settingsPage() {
	a.directory()
	ui.Column().Style(card).Children(func() {
		ui.Text("Defilade MOD Manager  " + version).Style(strong)
		if newer(a.update.Version, version) {
			a.button("下载 "+a.update.Version, a.downloadUpdate)
			ui.Text(a.update.Notes)
		}
		row(func() {
			a.button("清除下载缓存", func() {
				a.run("清除缓存", func(context.Context, *network) (func(), string, error) {
					return nil, "缓存已清除", os.RemoveAll(filepath.Join(dataDir, "cache"))
				})
			})
			a.button("打开日志目录", func() { mygo.Shell.OpenPath(dataDir) })
		})
	})
	ui.Text("操作日志").Style(strong)
	ui.Text(a.log).Style(muted)
}
func (a *desktop) networkPage() {
	mode, addr, user, password, strategy := ui.NewSignal(a.cfg.Mode), ui.NewSignal(a.cfg.Proxy), ui.NewSignal(a.cfg.User), ui.NewSignal(a.cfg.Password), ui.NewSignal(a.cfg.Strategy)
	ui.Column().Style(card).Children(func() {
		row(func() {
			ui.Text("网络代理").Style(strong)
			ui.Select(mode, []string{system, direct, custom})
			ui.Spacer()
			ui.Text("下载策略")
			ui.Select(strategy, []string{only, first, mirrorsFirst, automatic})
		})
		ui.Show(func() bool { return mode.Get() == custom }, func() {
			ui.TextInput(addr).Placeholder("http://127.0.0.1:7890 或 socks5h://127.0.0.1:1080")
			row(func() {
				ui.TextInput(user).Placeholder("用户名（可选）").Style(s.Grow(1))
				ui.TextInput(password).Password(true).Placeholder("密码").Style(s.Grow(1))
			})
		})
		read := func() settings {
			c := a.cfg
			c.Mode = mode.Peek()
			c.Proxy = strings.TrimSpace(addr.Peek())
			c.User = user.Peek()
			c.Password = password.Peek()
			c.Strategy = strategy.Peek()
			return c
		}
		row(func() {
			a.button("保存网络设置", func() {
				c := read()
				cl, e := httpClient(c)
				if e != nil {
					a.notify(e.Error())
					return
				}
				cl.CloseIdleConnections()
				if !a.save(c) {
					return
				}
				if c.Password != "" {
					e = mygo.Secrets.Set("proxy", []byte(c.Password))
				} else {
					e = mygo.Secrets.Delete("proxy")
				}
				if e != nil {
					a.notify("密码仅本次有效：" + e.Error())
					return
				}
				a.notify("网络设置已保存")
			})
			a.button("测试连接与镜像", func() {
				c := read()
				a.run("测速", func(ctx context.Context, _ *network) (func(), string, error) {
					n, e := connect(c, func(string, float64) {})
					if e != nil {
						return nil, "", e
					}
					defer n.client.CloseIdleConnections()
					result := n.testNetwork(ctx)
					mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Message: "网络测试", Detail: result})
					return nil, result, nil
				})
			})
		})
	})
	a.endpoints(true)
}
func (a *desktop) endpoints(mirror bool) {
	list := a.cfg.Sources
	title := "外部 MOD 数据源"
	hint := "HTTPS JSON 地址或本地 JSON 完整路径"
	if mirror {
		list = a.cfg.Mirrors
		title = "GitHub 下载镜像"
		hint = "https://mirror.example.com/{url}"
	} else {
		ui.Text("官方 · 多人扩容、性能优化、战报分析").Style(muted)
	}
	input, kind := ui.NewSignal(""), ui.NewSignal("全部")
	edit := -1
	save := func(entries []endpoint) {
		cfg := a.cfg
		if mirror {
			cfg.Mirrors = entries
		} else {
			cfg.Sources = entries
		}
		if a.save(cfg) {
			a.invalidate()
			if !mirror {
				a.refresh()
			} else {
				a.notify("镜像设置已保存")
			}
		}
	}
	ui.Text(title).Style(strong)
	row(func() {
		ui.TextInput(input).Placeholder(hint).Style(s.Grow(1))
		if mirror {
			ui.Select(kind, []string{"全部", "raw", "release"})
		}
		a.button("添加 / 保存", func() {
			e := endpoint{Address: strings.TrimSpace(input.Peek()), Kind: kind.Peek()}
			if mirror && !validMirror(e.Address) || !mirror && !(secureURL(e.Address) || filepath.IsAbs(e.Address)) {
				a.notify("请检查地址格式")
				return
			}
			next := slices.Clone(list)
			if edit < 0 {
				next = append(next, e)
			} else {
				next[edit] = e
			}
			if mirror {
				save(next)
				return
			}
			a.run("检查外部源", func(ctx context.Context, n *network) (func(), string, error) {
				if !a.confirm("仅添加可信作者的数据源", "MOD 可执行游戏脚本。\n"+e.Address) {
					return nil, "已取消", nil
				}
				src, err := n.source(ctx, e.Address)
				if err != nil {
					return nil, "", err
				}
				return func() { save(next) }, "已添加 " + src.Name, nil
			})
		})
	})
	for i, entry := range list {
		ui.Column().Style(card).Children(func() {
			ui.Text(entry.Address)
			row(func() {
				toggle := "停用"
				if entry.Disabled {
					toggle = "启用"
				}
				a.button(toggle, func() { next := slices.Clone(list); next[i].Disabled = !entry.Disabled; save(next) })
				a.button("编辑", func() { edit = i; input.Set(entry.Address); kind.Set(entry.Kind) })
				a.button("删除", func() { save(slices.Delete(slices.Clone(list), i, i+1)) })
				if i > 0 {
					a.button("上移", func() { next := slices.Clone(list); next[i], next[i-1] = next[i-1], next[i]; save(next) })
				}
				ui.Spacer()
				if mirror {
					ui.Text(entry.Kind).Style(muted)
				}
				a.button("测试", func() {
					a.run("测试", func(ctx context.Context, n *network) (func(), string, error) {
						if !mirror {
							src, e := n.source(ctx, entry.Address)
							return nil, fmt.Sprintf("%s · %d 个 MOD", src.Name, len(src.Mods)), e
						}
						k := entry.Kind
						if k == "全部" {
							k = "raw"
						}
						ms, e := n.probe(ctx, entry, k)
						if e != nil {
							return nil, "", e
						}
						return func() { next := slices.Clone(list); next[i].Latency = ms; save(next) }, fmt.Sprintf("%d ms", ms), nil
					})
				})
			})
		})
	}
}
func main() {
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
		secret, _ := mygo.Secrets.Get("proxy")
		cfg.Password = string(secret)
		a := newDesktop(cfg)
		a.win = mygo.NewWindow(mygo.WindowOptions{Title: "Defilade MOD Manager", Width: 1060, Height: 720, MinWidth: 900, MinHeight: 570, Content: ui.View(a.view)})
		a.win.OnReadyToShow(func() {
			if len(os.Args) == 2 && os.Args[1] == "--ci-capture" {
				go func() {
					time.Sleep(700 * time.Millisecond)
					png, e := a.win.CapturePage()
					if e != nil {
						log.Fatal(e)
					}
					if e = os.WriteFile("window.png", png, 0600); e != nil {
						log.Fatal(e)
					}
					mygo.App.Quit()
				}()
				return
			}
			a.host.Post(func() { a.scan(true) })
		})
	})
	if e := mygo.App.Run(); e != nil {
		log.Fatal(e)
	}
}
