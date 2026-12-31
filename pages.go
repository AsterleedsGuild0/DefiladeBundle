package main

import (
	"bytes"
	"context"
	"fmt"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (a *desktop) plugins() []string {
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(a.local.Components)) {
		if !isCore(id) {
			ids = append(ids, id)
		}
	}
	return ids
}
func (a *desktop) loaderPage() {
	a.directory()
	filter := ui.NewSignal(allLoaders)
	row(func() {
		ui.Spacer()
		ui.Select(filter, loaderChoices).Style(s.Width(158))
	})
	ui.Dynamic(func() {
		selected := filter.Get()
		if selected == allLoaders || selected == frameworkName(coreID) {
			a.dflCard(selected == allLoaders)
		}
		if selected == allLoaders || selected == frameworkName(seCore) {
			a.seCard()
		}
		for _, id := range []string{zhID, trainerID} {
			if selected == allLoaders || selected == frameworkName(id) {
				a.standaloneCard(id)
			}
		}
	})
}

func (a *desktop) dflCard(showModes bool) {
	if showModes && a.local.Components[seCore].Version != "" && a.local.Revision > 0 {
		row(func() {
			ui.Text("加载配置").Style(strong)
			ui.Spacer()
			if !a.local.SENeedsOriginal {
				a.button("仅 DFL", func() { a.action(switchMode, coreID) })
			}
			a.button("仅 DefiladeSE", func() { a.action(switchMode, seCore) })
			a.button("同时启用", func() { a.action(switchMode, coreID, seCore) })
		})
	}
	ui.Column().Style(card).Children(func() {
		row(func() {
			tile(pages[1], blue, blueTint)
			ui.Text("Defilade Framework Loader").Style(strong)
			ui.Spacer()
			if a.dfl.hasUpdate(a.local.Revision) {
				badge(fmt.Sprintf("可更新  r%d → r%d", a.local.Revision, a.dfl.Revision), amber, amberTint)
			} else if a.local.Revision > 0 {
				badge(fmt.Sprintf("已安装 r%d", a.local.Revision), green, greenTint)
			}
		})
		ui.Text(fmt.Sprintf("可用修订 r%d   ·   API %d   ·   保留 ANY_VERSION，允许加载未验证游戏版本", a.dfl.Revision, a.dfl.API)).Style(muted)
		if a.local.Root != "" {
			row(func() {
				ui.PrimaryButton("安装 / 更新 DFL").Disabled(a.busy).OnClick(func() { a.action(install, coreID) })
				if a.local.Revision > 0 {
					a.button("完整性检查", func() { a.action("完整性检查") })
					a.button(repair, func() { a.action(repair, coreID) })
					a.toggleButton(coreID)
					a.button("卸载 DFL", func() { a.action(uninstall, coreID) })
				}
			})
		}
		fold("依赖与文件详情", func() {
			for _, id := range a.plugins() {
				if framework(id) == coreID {
					ui.Text(a.local.Components[id].Name + " 依赖 DFL")
				}
			}
			for _, p := range slices.Sorted(maps.Keys(a.dfl.Files)) {
				ui.Text(p).Style(muted)
			}
			if h := a.local.Files[dll].Original; h != "" {
				ui.Text("原版 SHA256：" + h).Style(muted)
			}
		})
	})
}

func (a *desktop) seCard() {
	hasSE := a.local.Components[seCore].Version != ""
	ui.Column().Style(card).Children(func() {
		row(func() {
			tile(pages[1], violet, purpleTint)
			ui.Text("DefiladeSE").Style(strong)
			ui.Spacer()
			if hasSE {
				badge(a.local.Components[seCore].Version, green, greenTint)
			} else if ext, ok := a.manual[seCore]; ok {
				badge("手动安装 "+ext.Version, blue, blueTint)
			}
			a.button("获取安装包", func() { mygo.Shell.OpenExternal("https://www.nexusmods.com/defilade/mods/3?tab=files") })
		})
		if _, manual := a.manual[seCore]; manual {
			ui.Text("仅识别现有文件，不接管原版 DLL 备份、启停或卸载。").Style(muted)
		} else if a.local.Root != "" {
			row(func() {
				ui.PrimaryButton("从 ZIP 安装 / 更新").Disabled(a.busy).OnClick(func() { a.action(localImport) })
				a.button("导入目录", func() { a.action(localImport, "目录") })
				if hasSE {
					a.button("完整性检查", func() { a.action("完整性检查") })
					a.button("修复 SE", func() { a.action(repair, seCore) })
					if !a.local.SENeedsOriginal {
						a.toggleButton(seCore)
						a.button("卸载 SE", func() { a.action(uninstall, seCore) })
					}
				}
			})
		}
		if hasSE {
			if a.local.SENeedsOriginal {
				ui.Text(errSEBackup.Error()).Style(muted)
			}
			fold("DefiladeSE 依赖与文件", func() {
				for _, id := range a.plugins() {
					if isSE(id) {
						ui.Text(a.local.Components[id].Name + " 依赖 DefiladeSE")
					}
				}
				for _, name := range slices.Sorted(maps.Keys(a.local.Files)) {
					if a.local.Files[name].ID == seCore {
						ui.Text(name).Style(muted)
					}
				}
			})
		}
	})
}

func (a *desktop) standaloneCard(id string) {
	spec := standalone[id]
	it := a.items[id]
	ui.Row().Style(card).Children(func() {
		tile(pages[1], blue, blueTint)
		ui.Text(spec.name).Style(strong)
		ui.Text(spec.loader).Style(muted)
		ui.Spacer()
		if _, manual := a.manual[id]; manual {
			badge("未接管", amber, amberTint)
			return
		}
		c, installed := a.local.Components[id]
		if installed {
			ui.Text(c.Version).Style(muted)
			a.standaloneButton(id)
			a.button("卸载", func() { a.action(uninstall, id) })
		}
		if id == trainerID {
			a.button("蓝奏云 · "+trainerCode, a.openTrainer)
			a.button("导入 ZIP", func() { a.action(localImport) })
		} else if !installed || it.upgrade(c, a.local.Details[id]) {
			label := "安装汉化"
			if installed {
				label = "更新至 " + it.Latest.Version
			}
			ui.PrimaryButton(label).Disabled(func() bool {
				return a.busy.Get() || a.local.Root == "" || it.Err != "" || it.Latest.URL == ""
			}).OnClick(func() { a.action(install, id) })
		}
	})
}

func (a *desktop) standaloneButton(id string) {
	label := "停用"
	if a.local.Disabled[id] {
		label = "启用"
	}
	a.button(label, func() { a.action(toggleStandalone, id) })
}

func (a *desktop) toggleButton(id string) {
	label := "停用"
	if a.local.Disabled[id] {
		label = "启用"
	}
	a.button(label+" "+frameworkName(id), func() {
		var active []string
		for _, k := range []string{coreID, seCore} {
			if a.local.Components[k].Version != "" && (k == id) == a.local.Disabled[k] {
				active = append(active, k)
			}
		}
		a.action(switchMode, active...)
	})
}
func (a *desktop) cleanup() {
	if a.local.Root == "" {
		a.directory()
	}
	ids := a.plugins()
	ui.Dynamic(func() {
		h := a.health.Get()
		ui.Column().Style(card).Children(func() {
			row(func() {
				if h.Ready {
					tile("safe", green, greenTint)
				} else {
					tile(pages[2], amber, amberTint)
				}
				ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() { ui.Text(h.Title).Style(strong); ui.Text(h.Detail).Style(muted) })
				if h.Pending {
					a.button(recoverAction, func() { a.action(recoverAction) })
				} else if h.Legacy {
					a.button("重新接管", a.autoMigrate)
				} else if a.local.Root != "" {
					a.button("重新检查", a.inspect)
				}
			})
			if a.local.Root != "" {
				ui.Text(a.local.Root).Style(muted)
				if h.Date != "" {
					ui.Text(fmt.Sprintf("%s    ·    %s    ·    %d 个加载器    ·    %d 个 MOD    ·    %d 个受管文件", h.Date, h.Size, len(a.local.Components)-len(ids), len(ids), len(a.local.Files)))
				}
				fold("查看受管文件", func() {
					for _, p := range slices.Sorted(maps.Keys(a.local.Files)) {
						ui.Text(p).Style(muted)
					}
				})
			}
		})
		if h.Pending || h.Legacy {
			return
		}
		if r := h.Riptide; r.version != "" {
			ui.Column().Style(card).Children(func() {
				row(func() {
					ui.Text("逆潮 RIPTIDE · 安装记录 " + r.version).Style(strong)
					ui.Spacer()
					a.button("打开整合包备份", func() {
						dir, err := checked(a.local.Root, riptideDir)
						if err == nil {
							err = mygo.Shell.OpenPath(dir)
						}
						if err != nil {
							a.notify(err.Error())
						}
					})
				})
				if len(r.mods) > 0 {
					row(func() {
						ui.Text(strings.Join(r.mods, "、")).Style(muted, s.Grow(1), s.SingleLine(true))
						ui.Button(restoreRiptide).Disabled(func() bool { return a.busy.Get() || a.local.Components[seCore].Version == "" }).OnClick(func() { a.action(restoreRiptide) })
					})
				}
			})
		}
		for _, op := range []struct {
			name, desc, key string
			disabled        bool
			args            []string
		}{{removeMods, "独立 MOD 连同专用 DLL 移除，保留 DFL、DefiladeSE 和个人配置。", pages[0], len(ids) == 0, ids}, {restore, "移除受管 MOD 和加载器，恢复原版 DLL，保留个人配置。", pages[2], !h.Ready, slices.Collect(maps.Keys(a.local.Components))}, {clean, "额外删除受管的多人扩容配置，包括你修改过的内容。", "trash", h.Blocked || len(a.local.Files) == 0, nil}} {
			ui.Row().Style(card).Children(func() {
				if op.name == clean {
					tile(op.key, red, redTint)
				} else {
					tile(op.key, blue, blueTint)
				}
				ui.Column().Style(s.Grow(1), s.Gap(5)).Children(func() { ui.Text(op.name).Style(strong); ui.Text(op.desc).Style(muted) })
				b := ui.Button("查看变更").Disabled(func() bool { return a.busy.Get() || op.disabled }).OnClick(func() { a.action(op.name, op.args...) })
				if op.name == clean {
					b.Style(s.TextColor(red))
				}
			})
		}
		ui.Text("以上操作均需确认，不会清理其他注入器、游戏存档或玩家战报。").Style(muted)
	})
}
func (a *desktop) review(r *confirmation) {
	ui.ScrollView().Style(s.Grow(1), s.Gap(16)).Children(func() {
		ui.Text(r.title).Style(strong)
		ui.Column().Style(card).Children(func() { ui.Text(r.summary); fold("查看文件明细", func() { ui.Text(r.detail).Style(muted) }) })
	})
	row(func() {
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
			b.Style(s.Background(red))
		}
	})
}
func (a *desktop) networkPage() {
	timeout := ui.NewSignal(strconv.Itoa(int(a.cfg.timeout() / time.Second)))
	mode, addr, user, password, strategy := ui.NewSignal(a.cfg.Mode), ui.NewSignal(a.cfg.Proxy), ui.NewSignal(a.cfg.User), ui.NewSignal(a.cfg.Password), ui.NewSignal(a.cfg.Strategy)
	token := ui.NewSignal(a.cfg.Token)
	type verification struct{ token, message string }
	result := ui.NewSignal(verification{})
	draft := func() (settings, bool) {
		c := a.cfg
		c.Token = strings.TrimSpace(token.Peek())
		if issue := tokenIssue(c.Token); issue != "" {
			a.record("网络设置", "提示", issue)
			return c, false
		}
		seconds, err := strconv.Atoi(strings.TrimSpace(timeout.Peek()))
		if err != nil || seconds < 1 || seconds > 600 {
			a.notify("请求超时须为 1–600 秒的整数")
			return c, false
		}
		c.TimeoutSeconds = seconds
		c.Mode = mode.Peek()
		c.Proxy = strings.TrimSpace(addr.Peek())
		c.User = user.Peek()
		c.Password = password.Peek()
		c.Strategy = strategy.Peek()
		return c, true
	}
	verify := func() {
		c, ok := draft()
		if !ok {
			return
		}
		if c.Token == "" {
			a.record("验证令牌", "提示", "请先填写细粒度令牌，留空保存将使用匿名请求")
			return
		}
		result.Set(verification{})
		a.runWith(c, "验证令牌", func(ctx context.Context, n *network) (func(), string, error) {
			err := n.verifyToken(ctx)
			msg := "GitHub 已接受此令牌"
			if err != nil {
				msg = err.Error()
			}
			v := verification{c.Token, msg}
			if err == nil {
				if quota := n.quotaText(); quota != "" {
					v.message += " · " + quota
				}
			}
			return func() { result.Set(v) }, msg, err
		})
	}
	save := func() bool {
		c, ok := draft()
		if !ok {
			return false
		}
		cl, e := httpClient(c)
		if e != nil {
			a.notify(e.Error())
			return false
		}
		cl.CloseIdleConnections()
		changed := c.Password != a.cfg.Password || c.secretKey() != a.cfg.secretKey()
		newToken := c.Token != a.cfg.Token
		if changed || newToken || c.Mode != a.cfg.Mode || c.TimeoutSeconds != a.cfg.TimeoutSeconds {
			c.Timings = nil
		}
		if !a.save(c) {
			return false
		}
		if c.Timings == nil {
			a.probeQuota = ""
		}
		a.invalidate()
		var issues []string
		if changed {
			if e = storeSecret(c.secretKey(), c.Password); e != nil {
				issues = append(issues, "密码仅本次有效："+e.Error())
			}
		}
		if newToken {
			if e = storeSecret(tokenKey, c.Token); e != nil {
				issues = append(issues, "令牌仅本次有效："+e.Error())
			}
		}
		if len(issues) > 0 {
			a.notify(strings.Join(issues, "；"))
			return false
		}
		a.notify("网络设置已保存")
		return true
	}
	ui.Column().Style(card).Children(func() {
		row(func() {
			ui.Text("网络代理").Style(strong)
			ui.Spacer()
			ui.Select(mode, []string{direct, system, custom}).Style(s.Width(190))
		})
		ui.Show(func() bool { return mode.Get() == custom }, func() {
			ui.TextInput(addr).Placeholder("http://127.0.0.1:7890 或 socks5h://127.0.0.1:1080")
			row(func() {
				ui.TextInput(user).Placeholder("用户名（可选）").Style(s.Grow(1))
				ui.TextInput(password).Password(true).Placeholder("密码").Style(s.Grow(1))
			})
		})
		row(func() {
			ui.Text("请求超时（秒）").Style(strong)
			ui.Spacer()
			ui.TextInput(timeout).Placeholder("1–600").Style(s.Width(190))
		})
		row(func() {
			ui.Text("GitHub 下载线路").Style(strong)
			ui.Spacer()
			ui.Select(strategy, options(a.cfg)).Style(s.Width(190))
		})
		ui.Text(func() string {
			switch strategy.Get() {
			case only:
				return "仅连接官方地址。测速不会访问第三方镜像。"
			case first:
				return "官方失败时按列表顺序尝试第三方镜像。"
			case automatic:
				return "根据测速结果优先使用耗时最短的线路，未测速时官方优先。"
			}
			return "优先使用所选镜像，不支持的资源或失败的请求回退到官方。"
		}).Style(muted)
		row(func() {
			ui.Text("GitHub 令牌（可选）").Style(strong)
			ui.TextInput(token).Password(true).Placeholder("github_pat_…").Label("GitHub 令牌输入框").Style(s.Basis(0), s.Grow(1), s.MinWidth(0))
			a.button("验证令牌", verify)
			ui.Button("创建细粒度令牌").Style(flat).OnClick(func() { mygo.Shell.OpenExternal(tokenPage) })
		})
		ui.Dynamic(func() {
			value := strings.TrimSpace(token.Get())
			switch issue := tokenIssue(value); {
			case issue != "":
				ui.Text(issue).Style(muted, s.TextColor(red))
			case value == "":
				ui.Text("留空使用匿名额度（每个 IP 每小时 60 次）。仅支持细粒度令牌（Fine-grained PAT）。").Style(muted)
			default:
				msg := "细粒度令牌（Fine-grained PAT）· 可先验证再保存"
				if v := result.Get(); v.token == value {
					msg = "细粒度令牌 · " + v.message
				}
				ui.Text(msg).Style(muted)
			}
		})
		ui.Text("公开仓库无需额外权限。验证不会保存设置；保存后令牌存入系统密钥库，只发给 api.github.com。").Style(muted)
		row(func() {
			ui.PrimaryButton("保存设置").Disabled(a.busy).OnClick(func() { save() })
			a.button("保存并测速", func() {
				if !save() {
					return
				}
				a.run("线路测速", func(ctx context.Context, n *network) (func(), string, error) {
					res := n.measure(ctx, routeName(n.cfg.Strategy) != only)
					if ctx.Err() != nil {
						return nil, "", ctx.Err()
					}
					notices := n.notices()
					if n.probeDetail != "" {
						notices = append(notices, n.probeDetail)
					}
					quota := strings.TrimSpace(strings.Join(notices, "\n") + "\n" + n.quotaText())
					return func() {
						c := a.cfg
						c.Timings = res
						if !a.save(c) {
							a.record("线路测速", "失败", "测速结果保存失败，仍显示上次结果")
							return
						}
						a.probeQuota = quota
						a.invalidate()
						level, summary := probeSummary(res)
						if rate, _ := res[only+"/release"].sample(true); rate != "—" {
							summary = "官方附件 " + rate + " · " + summary
						}
						if level != "成功" {
							summary += "；请在网络设置查看失败原因"
						}
						if len(notices) > 0 {
							if level == "成功" {
								level = "提示"
							}
							summary += "；" + strings.Join(notices, "；")
						}
						a.record("线路测速", level, summary)
					}, "", nil
				})
			})
			if a.cfg.Strategy != only {
				a.button("刷新镜像列表", a.refreshMirrors)
			}
		})
	})
	ui.Column().Style(card).Children(func() {
		timings := a.cfg.Timings
		api := timings["api"]
		row(func() {
			ui.Text("官方 API · " + api.latency(true)).Style(strong)
			ui.Spacer()
			if len(timings) > 0 {
				_, summary := probeSummary(timings)
				ui.Text(summary).Style(muted)
			}
		})
		if a.probeQuota != "" {
			for line := range strings.SplitSeq(a.probeQuota, "\n") {
				ui.Text("上次测速 · " + line).Style(muted)
			}
		}
		failure := func(label string, v measurement) {
			if v.Err != "" {
				ui.Text(label+"："+probeReason(v.Err)).Style(muted, s.TextColor(red))
			}
		}
		failure("官方 API", api)
		columns := func(total, rate, sample, raw string) {
			ui.Text(total).Style(muted, s.Width(85))
			ui.Text(rate).Style(muted, s.Width(112))
			ui.Text(sample).Style(muted, s.Width(102))
			ui.Text(raw).Style(muted, s.Width(82))
		}
		row(func() {
			ui.Text("线路").Style(strong, s.Basis(0), s.Grow(1))
			columns("附件耗时", "平均下载速率", "样本（字节）", "Raw")
		})
		for _, m := range append([]endpoint{{Name: only, Raw: true, Release: true}}, a.cfg.Mirrors...) {
			asset, raw := timings[m.Name+"/release"], timings[m.Name+"/raw"]
			row(func() {
				ui.Text(m.Name).Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).Tooltip(m.Name + " " + m.Address)
				rate, sample := asset.sample(m.Release)
				columns(asset.latency(m.Release), rate, sample, raw.latency(m.Raw))
			})
			if m.Release {
				failure(m.Name+" · 附件", asset)
			}
			if m.Raw {
				failure(m.Name+" · Raw", raw)
			}
		}
		ui.Text("速率按完整附件大小和总耗时计算，包含连接与校验时间。小文件测速仅供参考。").Style(muted)
		ui.Text("版本和校验值始终来自官方。镜像只传输可校验的文件。").Style(muted)
	})
}
func (a *desktop) refreshMirrors() {
	a.run("更新镜像列表", func(ctx context.Context, n *network) (func(), string, error) {
		b, e := n.metadata(ctx, "https://raw.githubusercontent.com/"+project+"/main/mirrors.json")
		if e != nil {
			return nil, "", e
		}
		if _, e = parseMirrors(b); e != nil {
			return nil, "", e
		}
		if e = atomicWrite(filepath.Join(dataDir, "mirrors.json"), bytes.NewReader(b)); e != nil {
			return nil, "", e
		}
		return func() {
			c := a.cfg
			normalize(&c)
			c.Timings = nil
			if a.save(c) {
				a.probeQuota = ""
				a.invalidate()
			}
		}, "镜像列表已更新", nil
	})
}
func (e endpoint) consentKey() string { return digest([]byte("custom-source-v1\x00" + e.Address)) }
func (e endpoint) trusted() bool      { return !e.Disabled && e.Consent == e.consentKey() }
func (a *desktop) trustSource(old, addr string) bool {
	detail := "此源未经社区平台审核，作者可随时更改内容。MOD 可执行脚本并读写本机文件。请核对地址，仅继续使用你信任的来源。\n"
	if old != "" && old != addr {
		detail += "原地址：" + old + "\n"
	}
	detail += "地址：" + addr
	result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Type: mygo.MessageWarning, Message: "信任这个自定义数据源？", Detail: detail, Buttons: []string{"取消", "我了解风险，继续"}, CancelButton: 0, DefaultButton: 0})
	return err == nil && result.Button == 1
}
func (a *desktop) sources() {
	list := a.cfg.Sources
	input := ui.NewSignal("")
	alias := ui.NewSignal("")
	edit := -1
	save := func(next []endpoint) {
		c := a.cfg
		c.Sources = next
		if a.save(c) {
			for id, it := range a.items {
				if validHash(it.Mod.Source) {
					delete(a.items, id)
				}
			}
			a.invalidate()
			a.refresh()
		}
	}
	authorize := func(next []endpoint, index int, old string) {
		entry := &next[index]
		a.run("检查外部源", func(ctx context.Context, n *network) (func(), string, error) {
			if !a.trustSource(old, entry.Address) {
				return nil, "已取消", nil
			}
			src, e := n.source(ctx, entry.Address)
			if e != nil {
				return nil, "", e
			}
			entry.Consent = entry.consentKey()
			return func() { save(next) }, "已确认 " + src.Name, nil
		})
	}
	ui.Row().Style(card).Children(func() {
		tile(pages[3], blue, blueTint)
		ui.Column().Style(s.Gap(5)).Children(func() {
			ui.Text("内置数据源").Style(strong)
			ui.Text("多人扩容、性能优化、战报分析、汉化补丁、单人训练器（手动下载）").Style(muted)
		})
		ui.Spacer()
		badge(fmt.Sprintf("内置  ·  %d 个 MOD", len(builtins)), blue, blueTint)
	})
	ui.Row().Style(card).Children(func() {
		ui.Text(community).Style(strong)
		status := a.sourceInfo[registrySource]
		if !registryConfigured() {
			status = "此构建未配置社区源"
		} else if a.cfg.RegistryDisabled {
			status = "已停用"
		} else if status == "" {
			status = "待检测"
		}
		ui.Text(status).Style(muted, s.Grow(1), s.SingleLine(true)).Tooltip(status)
		if registryConfigured() {
			label := "停用社区源"
			if a.cfg.RegistryDisabled {
				label = "启用社区源"
			}
			a.button(label, func() {
				cfg := a.cfg
				cfg.RegistryDisabled = !cfg.RegistryDisabled
				if a.save(cfg) {
					for id, it := range a.items {
						if it.Registry != nil {
							delete(a.items, id)
						}
					}
					a.invalidate()
					a.refresh()
				}
			})
		}
	})
	ui.Column().Style(card).Children(func() {
		row(func() {
			ui.Text("第三方数据源").Style(strong)
			ui.Spacer()
			a.button("复制聚合源模板", func() {
				mygo.Clipboard.WriteText(sourceTemplate)
				a.notify("已复制 DFL 和 SE 聚合源 JSON 模板")
			})
		})
		ui.TextInput(alias).Placeholder("自定义名称（可选，默认使用清单名称）")
		row(func() {
			ui.TextInput(input).Placeholder("GitHub 用户/仓库、HTTPS 地址或本地 JSON").Style(s.Grow(1))
			a.button("浏览", func() {
				paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: "选择 MOD 数据源 JSON"})
				if e != nil {
					a.notify(e.Error())
				} else if len(paths) > 0 {
					input.Set(paths[0])
				}
			})
			a.button("添加 / 保存", func() {
				addr, err := sourceAddress(input.Peek())
				if err != nil {
					a.notify(err.Error())
					return
				}
				entry := endpoint{Address: addr, Name: strings.TrimSpace(alias.Peek())}
				for j, old := range list {
					if j != edit && old.Address == addr {
						a.notify("数据源已存在")
						return
					}
				}
				next := slices.Clone(list)
				if edit < 0 {
					authorize(append(next, entry), len(next), "")
					return
				}
				if next[edit].Address == addr {
					next[edit].Name = entry.Name
					save(next)
					return
				}
				entry.Disabled = next[edit].Disabled
				next[edit] = entry
				authorize(next, edit, list[edit].Address)
			})
		})
	})
	for i, entry := range list {
		ui.Column().Style(card).Children(func() {
			title := a.sourceInfo[entry.Address]
			toggle := "停用"
			if title == "" {
				title = "待检测"
			}
			if !entry.trusted() {
				title = "待确认风险"
				if entry.Disabled {
					title = "已停用"
				}
				toggle = "启用"
			}
			if entry.Name != "" && !strings.HasPrefix(title, entry.Name) {
				title = entry.Name + " · " + title
			}
			ui.Text(title).Style(strong)
			ui.Text(entry.Address).Style(muted)
			row(func() {
				a.button(toggle, func() {
					next := slices.Clone(list)
					next[i].Disabled = entry.trusted()
					next[i].Consent = ""
					if next[i].Disabled {
						save(next)
						return
					}
					authorize(next, i, "")
				})
				a.button("编辑", func() { edit = i; input.Set(entry.Address); alias.Set(entry.Name) })
				a.button("删除", func() { save(slices.Delete(slices.Clone(list), i, i+1)) })
				if i > 0 {
					a.button("上移", func() { next := slices.Clone(list); next[i], next[i-1] = next[i-1], next[i]; save(next) })
				}
				a.button("测试", func() {
					a.run("测试数据源", func(ctx context.Context, n *network) (func(), string, error) {
						if !entry.trusted() && !a.trustSource("", entry.Address) {
							return nil, "已取消", nil
						}
						src, e := n.source(ctx, entry.Address)
						return nil, src.summary(), e
					})
				})
			})
		})
	}
}
func (a *desktop) logs() {
	filter := ui.NewSignal("全部")
	row(func() {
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
			ui.Column().Style(card).Children(func() {
				row(func() {
					ui.Text(v.Time).Style(muted)
					ui.Text(v.Task).Style(strong)
					ui.Spacer()
					switch v.Level {
					case "失败":
						badge(v.Level, red, redTint)
						a.button("复制错误", func() { mygo.Clipboard.WriteText(v.Message) })
					case "成功":
						badge(v.Level, green, greenTint)
					default:
						badge(v.Level, blue, blueTint)
					}
				})
				ui.Text(v.Message).Style(muted)
			})
		}
		if count == 0 {
			ui.Text("本次运行暂无匹配记录").Style(muted)
		}
	})
}
func (a *desktop) measureCache() {
	go func() {
		var total int64
		dir := filepath.Join(dataDir, "cache")
		filepath.Walk(dir, func(_ string, f os.FileInfo, e error) error {
			if e == nil && f.Mode().IsRegular() {
				total += f.Size()
			}
			return nil
		})
		a.host.Post(func() { a.cacheSize.Set(byteSize(total)) })
	}()
}
func (a *desktop) openDataDir() {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		a.notify(err.Error())
		return
	}
	if err := mygo.Shell.OpenPath(dataDir); err != nil {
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
			if root, err := gamePath(c.Game); err == nil {
				s, err := readState(root)
				if err == nil {
					a.local = s
				} else {
					a.notify(err.Error())
				}
			}
			a.items = builtinItems()
			a.sourceInfo = map[string]string{}
			a.invalidate()
			a.inspect()
		}, "导入完成，请检查更新以刷新数据源", nil
	})
}

func (a *desktop) settingsPage() {
	theme := ui.NewSignal(a.cfg.Theme)
	check := ui.NewSignal(a.cfg.CheckUpdates)
	ui.Column().Style(card).Children(func() {
		row(func() {
			ui.Text("外观").Style(strong)
			ui.Spacer()
			ui.Select(theme, []string{follow, "浅色", "深色"})
		})
		row(func() {
			ui.Checkbox(check, "启动时检查管理器、DFL 和 MOD 更新")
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
	})
	ui.Column().Style(card).Children(func() {
		row(func() {
			ui.Column().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text("管理器数据").Style(strong)
				ui.Text(dataDir).Style(muted, s.SingleLine(true)).Tooltip(dataDir)
			})
			a.button("打开数据目录", a.openDataDir)
		})
		row(func() {
			ui.Button("打开游戏备份目录").Disabled(func() bool { return a.busy.Get() || a.local.Root == "" || len(originals(a.local)) == 0 }).OnClick(func() {
				dir, e := checked(gameStore(a.local.Root), "backups")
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
	ui.Row().Style(card).Children(func() {
		ui.Text("下载缓存").Style(strong)
		ui.Text(a.cacheSize).Style(muted)
		ui.Spacer()
		a.button("清除下载缓存", func() {
			a.run("清除缓存", func(context.Context, *network) (func(), string, error) {
				return a.measureCache, "缓存已清除", os.RemoveAll(filepath.Join(dataDir, "cache"))
			})
		})
	})
	ui.Column().Style(card).Children(func() {
		row(func() {
			ui.Image(logo).Style(s.Width(46), s.Height(46))
			ui.Text("Defilade MOD Manager").Style(strong)
			ui.Text(version).Style(muted)
			ui.Spacer()
			a.button("项目主页", func() { mygo.Shell.OpenExternal("https://github.com/" + project) })
		})
		if !stableManager(version) {
			ui.Text("开发构建不自动切换到正式版。请从项目主页获取匹配的构建。").Style(muted)
		} else if a.update.managerUpdate() {
			a.button("更新至 "+a.update.Version, a.askUpdate)
			ui.Text(a.update.Notes)
		}
	})
}
