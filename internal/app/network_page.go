package app

import (
	"bytes"
	"context"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (a *desktop) networkPage() {
	timeout := ui.NewSignal(strconv.Itoa(int(a.cfg.Timeout() / time.Second)))
	mode, addr, user, password, strategy := ui.NewSignal(a.cfg.Mode), ui.NewSignal(a.cfg.Proxy), ui.NewSignal(a.cfg.User), ui.NewSignal(a.cfg.Password), ui.NewSignal(a.cfg.Strategy)
	token := ui.NewSignal(a.cfg.Token)
	save := func() bool {
		c := a.cfg
		seconds, err := strconv.Atoi(strings.TrimSpace(timeout.Peek()))
		if err != nil || seconds < 1 || seconds > 600 {
			a.notify("请求超时须为 1–600 秒的整数")
			return false
		}
		c.TimeoutSeconds = seconds
		c.Mode = mode.Peek()
		c.Proxy = strings.TrimSpace(addr.Peek())
		c.User = user.Peek()
		c.Password = password.Peek()
		c.Strategy = strategy.Peek()
		c.Token = strings.TrimSpace(token.Peek())
		if !tokenPattern.MatchString(c.Token) {
			a.notify("GitHub 令牌含有无效字符")
			return false
		}
		cl, e := transport.HTTPClient(c)
		if e != nil {
			a.notify(e.Error())
			return false
		}
		cl.CloseIdleConnections()
		changed := c.Password != a.cfg.Password || c.SecretKey() != a.cfg.SecretKey()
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
			if e = storeSecret(c.SecretKey(), c.Password); e != nil {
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
	ui.Column().Style(widgets.Card).Children(func() {
		widgets.Row(func() {
			ui.Text("网络代理").Style(widgets.Strong)
			ui.Spacer()
			ui.Select(mode, []string{transport.Direct, transport.System, transport.Custom}).Style(s.Width(190))
		})
		proxyCheck := ui.NewSignal(0)
		ui.Dynamic(func() {
			proxyCheck.Get()
			if mode.Get() != transport.Direct && transport.SteamAcceleratesGitHub() {
				ui.Text("检测到 Steam++ 正在加速 GitHub。请先暂停 Steam++ 加速，否则代理连接可能失败或下载超时。").Style(
					s.Width(s.Fill), s.TextColor(widgets.Amber), s.Background(widgets.AmberTint), s.Padding(10, 12), s.Radius(7), s.FontSize(13))
			}
		})
		ui.Show(func() bool { return mode.Get() == transport.Custom }, func() {
			widgets.Row(func() {
				ui.TextInput(addr).Placeholder("http://127.0.0.1:7890 或 socks5://127.0.0.1:1080").Style(s.Grow(1))
				a.button("测试连接", func() {
					proxyCheck.Set(proxyCheck.Peek() + 1)
					c := a.cfg
					c.Mode, c.Proxy, c.User, c.Password = transport.Custom, strings.TrimSpace(addr.Peek()), user.Peek(), password.Peek()
					a.runWith(c, "测试代理", func(ctx context.Context, n *network) (func(), string, error) {
						r, err := n.get(ctx, "https://api.github.com/", nil)
						if err != nil {
							return nil, "", err
						}
						r.Body.Close()
						return nil, "代理连接成功 · api.github.com · " + r.Proto, nil
					})
				})
			})
			widgets.Row(func() {
				ui.TextInput(user).Placeholder("用户名（可选）").Style(s.Grow(1))
				ui.TextInput(password).Password(true).Placeholder("密码").Style(s.Grow(1))
			})
		})
		widgets.Row(func() {
			ui.Text("请求超时（秒）").Style(widgets.Strong)
			ui.Spacer()
			ui.TextInput(timeout).Placeholder("1–600").Style(s.Width(190))
		})
		widgets.Row(func() {
			ui.Text("GitHub 下载线路").Style(widgets.Strong)
			ui.Spacer()
			ui.Select(strategy, options(a.cfg)).Style(s.Width(190))
		})
		ui.Text(func() string {
			switch strategy.Get() {
			case transport.Only:
				return "仅连接官方地址。测速不会访问第三方镜像。"
			case transport.First:
				return "官方失败时按列表顺序尝试第三方镜像。"
			case transport.Automatic:
				return "根据测速结果优先使用耗时最短的线路，未测速时官方优先。"
			}
			return "优先使用所选镜像，不支持的资源或失败的请求回退到官方。"
		}).Style(widgets.Muted)
		widgets.Row(func() {
			ui.Text("GitHub 令牌（可选）").Style(widgets.Strong)
			ui.Spacer()
			ui.Button("创建令牌").Style(widgets.Flat).OnClick(func() { mygo.Shell.OpenExternal(tokenPage) })
			ui.TextInput(token).Password(true).Placeholder("github_pat_…").Style(s.Width(300))
		})
		ui.Text("检查更新使用 GitHub API，匿名时每个 IP 每小时限 60 次，填写令牌后为 5000 次。创建时不要勾选任何权限。令牌保存在系统密钥库，只发送给 api.github.com。").Style(widgets.Muted)
		widgets.Row(func() {
			ui.PrimaryButton("保存设置").Disabled(a.busy).OnClick(func() { save() })
			a.button("保存并测速", func() {
				if !save() {
					return
				}
				a.run("线路测速", func(ctx context.Context, n *network) (func(), string, error) {
					res := n.measure(ctx, routeName(n.cfg.Strategy) != transport.Only)
					if ctx.Err() != nil {
						return nil, "", ctx.Err()
					}
					quota := n.quotaText()
					notices := n.notices()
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
						if rate, _ := res[transport.Only+"/release"].Sample(true); rate != "—" {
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
			if a.cfg.Strategy != transport.Only {
				a.button("刷新镜像列表", a.refreshMirrors)
			}
		})
	})
	ui.Column().Style(widgets.Card).Children(func() {
		timings := a.cfg.Timings
		api := timings["api"]
		widgets.Row(func() {
			ui.Text("官方 API · " + api.Latency(true)).Style(widgets.Strong)
			ui.Spacer()
			if len(timings) > 0 {
				_, summary := probeSummary(timings)
				ui.Text(summary).Style(widgets.Muted)
			}
		})
		if a.probeQuota != "" {
			ui.Text("上次测速 · " + a.probeQuota).Style(widgets.Muted)
		}
		failure := func(label string, v transport.Measurement) {
			if v.Err != "" {
				ui.Text(label+"："+probeReason(v.Err)).Style(widgets.Muted, s.TextColor(widgets.Red))
			}
		}
		failure("官方 API", api)
		columns := func(total, rate, sample, raw string) {
			ui.Text(total).Style(widgets.Muted, s.Width(85))
			ui.Text(rate).Style(widgets.Muted, s.Width(112))
			ui.Text(sample).Style(widgets.Muted, s.Width(102))
			ui.Text(raw).Style(widgets.Muted, s.Width(82))
		}
		widgets.Row(func() {
			ui.Text("线路").Style(widgets.Strong, s.Basis(0), s.Grow(1))
			columns("附件耗时", "平均下载速率", "样本（字节）", "Raw")
		})
		for _, m := range append([]transport.Endpoint{{Name: transport.Only, Raw: true, Release: true}}, a.cfg.Mirrors...) {
			asset, raw := timings[m.Name+"/release"], timings[m.Name+"/raw"]
			widgets.Row(func() {
				ui.Text(m.Name).Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).Tooltip(m.Name + " " + m.Address)
				rate, sample := asset.Sample(m.Release)
				columns(asset.Latency(m.Release), rate, sample, raw.Latency(m.Raw))
			})
			if m.Release {
				failure(m.Name+" · 附件", asset)
			}
			if m.Raw {
				failure(m.Name+" · Raw", raw)
			}
		}
		ui.Text("速率按完整附件大小和总耗时计算，包含连接与校验时间。小文件测速仅供参考。").Style(widgets.Muted)
		ui.Text("版本和校验值始终来自官方。镜像只传输可校验的文件。").Style(widgets.Muted)
	})
}
func (a *desktop) refreshMirrors() {
	a.run("更新镜像列表", func(ctx context.Context, n *network) (func(), string, error) {
		b, e := n.metadata(ctx, "https://raw.githubusercontent.com/"+project+"/main/internal/network/mirrors.json")
		if e != nil {
			return nil, "", e
		}
		if _, e = transport.ParseMirrors(b); e != nil {
			return nil, "", e
		}
		if e = storage.AtomicWrite(filepath.Join(platform.DataDir, "mirrors.json"), bytes.NewReader(b)); e != nil {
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
