package app

import (
	"bytes"
	"context"
	"errors"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type networkForm struct {
	mode, proxy, user, password, timeout, strategy, token string
}

func (f networkForm) settings(c transport.Settings, testingConnection bool) (transport.Settings, error) {
	c.Token = strings.TrimSpace(f.token)
	// A bad token must not prevent the independent anonymous check.
	if !testingConnection {
		if issue := tokenIssue(c.Token); issue != "" {
			return c, errors.New(issue)
		}
	}
	seconds, err := strconv.Atoi(strings.TrimSpace(f.timeout))
	if err != nil || seconds < 1 || seconds > 600 {
		return c, errors.New("请求超时须为 1–600 秒的整数")
	}
	c.TimeoutSeconds = seconds
	c.Mode, c.Proxy = f.mode, strings.TrimSpace(f.proxy)
	c.User, c.Password, c.Strategy = f.user, f.password, f.strategy
	return c, nil
}

func steamProxyHint(mode, addr string) string {
	const mapping = "hosts 的 Steam++ 区段将部分 GitHub 域名指向本机。"
	switch mode {
	case transport.System:
		return mapping + "系统代理可能绕过部分地址。若连接异常，请检查代理例外，或暂停 GitHub 加速后重试。"
	case transport.Custom:
		scheme, _, _ := strings.Cut(strings.TrimSpace(addr), "://")
		switch strings.ToLower(scheme) {
		case "socks5":
			return mapping + "SOCKS5 在本机解析域名，可能把回环地址发给代理。若连接异常，可改用 SOCKS5H 或暂停 GitHub 加速。"
		case "http", "https", "socks5h":
			return mapping + "此模式由代理解析目标域名，通常无需调整。若代理也在本机且连接异常，可暂停 GitHub 加速后重试。"
		}
	}
	return ""
}

func connectionLine(text string, ok bool) {
	color := widgets.Amber
	if ok {
		color = widgets.Green
	}
	ui.Text(text).Style(widgets.Muted, s.Width(s.Fill), s.TextColor(color))
}

func (a *desktop) networkPage() {
	timeout := ui.NewSignal(strconv.Itoa(int(a.cfg.Timeout() / time.Second)))
	mode, addr, user, password, strategy := ui.NewSignal(a.cfg.Mode), ui.NewSignal(a.cfg.Proxy), ui.NewSignal(a.cfg.User), ui.NewSignal(a.cfg.Password), ui.NewSignal(a.cfg.Strategy)
	token := ui.NewSignal(a.cfg.Token)
	type verification struct {
		form       networkForm
		message    string
		connection connectionReport
	}
	result := ui.NewSignal(verification{})
	proxyCheck := ui.NewSignal(0)
	form := func() networkForm {
		return networkForm{mode.Get(), addr.Get(), user.Get(), password.Get(), timeout.Get(), strategy.Get(), token.Get()}
	}
	draft := func(f networkForm, testingConnection bool) (transport.Settings, bool) {
		proxyCheck.Set(proxyCheck.Peek() + 1)
		c, err := f.settings(a.cfg, testingConnection)
		if err != nil {
			a.record("网络设置", "提示", err.Error())
			return c, false
		}
		return c, true
	}
	test := func() {
		f := form()
		c, ok := draft(f, true)
		if !ok {
			return
		}
		result.Set(verification{})
		a.runWith(c, "测试连接", func(ctx context.Context, n *network) (func(), string, error) {
			report := n.checkConnection(ctx)
			if err := ctx.Err(); err != nil {
				return nil, "", err
			}
			return func() {
				result.Set(verification{form: f, connection: report})
				level, msg := report.summary()
				a.record("测试连接", level, msg)
			}, "", nil
		})
	}
	verify := func() {
		f := form()
		c, ok := draft(f, false)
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
			v := verification{form: f, message: msg}
			if err == nil {
				if quota := n.quotaText(); quota != "" {
					v.message += " · " + quota
				}
			}
			return func() { result.Set(v) }, msg, err
		})
	}
	save := func() {
		c, ok := draft(form(), false)
		if !ok {
			return
		}
		cl, e := transport.HTTPClient(c)
		if e != nil {
			a.notify(e.Error())
			return
		}
		cl.CloseIdleConnections()
		changed := c.Password != a.cfg.Password || c.SecretKey() != a.cfg.SecretKey()
		newToken := c.Token != a.cfg.Token
		if changed || newToken || c.Mode != a.cfg.Mode || c.TimeoutSeconds != a.cfg.TimeoutSeconds {
			c.ClearTimings()
		}
		if !a.save(c) {
			return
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
			return
		}
		a.notify("网络设置已保存")
	}
	ui.Column().Style(widgets.Card).Children(func() {
		widgets.Row(func() {
			ui.Text("网络代理").Style(widgets.Strong)
			ui.Spacer()
			ui.Select(mode, []string{transport.Direct, transport.System, transport.Custom}).Style(s.Width(190))
			a.button("测试连接", test)
		})
		ui.Dynamic(func() {
			v := result.Get()
			r := v.connection
			if r.anonymous == "" || v.form != form() {
				return
			}
			connectionLine(r.anonymous, r.anonymousOK)
			if r.token != "" {
				connectionLine(r.token, r.tokenOK)
			}
		})
		ui.Dynamic(func() {
			proxyCheck.Get()
			m := mode.Get()
			if m == transport.Direct || !transport.SteamAcceleratesGitHub() {
				return
			}
			// Editing the address updates the advice without reopening hosts on every keystroke.
			ui.Dynamic(func() {
				if hint := steamProxyHint(m, addr.Get()); hint != "" {
					ui.Text(hint).Style(s.Width(s.Fill), s.TextColor(widgets.Amber), s.Background(widgets.AmberTint), s.Padding(10, 12), s.Radius(7), s.FontSize(13))
				}
			})
		})
		ui.Show(func() bool { return mode.Get() == transport.Custom }, func() {
			widgets.Row(func() {
				ui.TextInput(addr).Placeholder("http://127.0.0.1:7890 或 socks5://127.0.0.1:1080").Style(s.Grow(1))
			})
			widgets.Row(func() {
				ui.TextInput(user).Placeholder("用户名（可选）").Style(s.Grow(1))
				ui.TextInput(password).Password(true).Placeholder("密码").Style(s.Grow(1))
			})
		})
		widgets.Row(func() {
			ui.Text("请求超时（秒）").Style(widgets.Strong)
			ui.Spacer()
			ui.TextInput(timeout).Placeholder("1–600").Label("请求超时输入框").Style(s.Width(190))
		})
		widgets.Row(func() {
			ui.Text("GitHub 下载线路").Style(widgets.Strong)
			ui.Spacer()
			ui.Dynamic(func() {
				a.probeRevision.Get()
				ui.Select(strategy, options(a.cfg)).Style(s.Width(190))
			})
		})
		ui.Text(func() string {
			switch strategy.Get() {
			case transport.Only:
				return "下载仅使用 GitHub 官方。手动测速访问第三方镜像前会请你确认。"
			case transport.First:
				return "官方失败时按列表顺序尝试第三方镜像。"
			case transport.Automatic:
				return "根据测速结果优先使用耗时最短的线路，未测速时官方优先。"
			}
			return "优先使用所选镜像，不支持的资源或失败的请求回退到官方。"
		}).Style(widgets.Muted)
		widgets.Row(func() {
			ui.Text("GitHub 令牌（可选）").Style(widgets.Strong)
			ui.TextInput(token).Password(true).Placeholder("github_pat_…").Label("GitHub 令牌输入框").Style(s.Basis(0), s.Grow(1), s.MinWidth(0))
			a.button("验证令牌", verify)
			ui.Button("创建细粒度令牌").Style(widgets.Flat).OnClick(func() { mygo.Shell.OpenExternal(tokenPage) })
		})
		ui.Dynamic(func() {
			value := strings.TrimSpace(token.Get())
			switch issue := tokenIssue(value); {
			case issue != "":
				ui.Text(issue).Style(widgets.Muted, s.TextColor(widgets.Red))
			case value == "":
				ui.Text("留空使用匿名额度（每个 IP 每小时 60 次）。仅支持细粒度令牌（Fine-grained PAT）。").Style(widgets.Muted)
			default:
				msg := "细粒度令牌（Fine-grained PAT）· 可先验证再保存"
				if v := result.Get(); v.message != "" && v.form == form() {
					msg = "上次验证 · " + v.message
				}
				ui.Text(msg).Style(widgets.Muted)
			}
		})
		ui.Text("「测试连接」分别检查匿名访问和已填令牌，不保存设置。令牌只发给 api.github.com，保存时存入系统密钥库。").Style(widgets.Muted)
		widgets.Row(func() {
			ui.PrimaryButton("保存设置").Disabled(a.busy).OnClick(save)
		})
	})

	confirm := ui.NewSignal(false)
	var pending string
	start := func(route string) {
		a.run("线路测速", func(ctx context.Context, n *network) (func(), string, error) {
			return a.measureRoutes(ctx, n, route)
		})
	}
	request := func(route string) {
		if route != transport.Only && len(a.cfg.Mirrors) > 0 &&
			(routeName(a.cfg.Strategy) == transport.Only || strategy.Peek() == transport.Only) {
			pending = route
			confirm.Set(true)
			return
		}
		start(route)
	}
	ui.AlertDialog(confirm, "允许访问第三方镜像测速？", func() string {
		var hosts []string
		for _, m := range a.cfg.Mirrors {
			if pending == "" || m.Name == pending {
				u, _ := url.Parse(m.Address)
				hosts = append(hosts, u.Host)
			}
		}
		return "本次测速将从以下镜像下载样本，不会更改下载线路。GitHub 令牌只发给 api.github.com。\n\n" + strings.Join(hosts, "、")
	}, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "继续测速", OnClick: func() { start(pending) }})
	ui.Dynamic(func() {
		a.probeRevision.Get()
		a.probePanel(request)
	})
}

func (a *desktop) probePanel(request func(string)) {
	ui.Column().Style(widgets.Card).Children(func() {
		timings := a.cfg.Timings
		widgets.Row(func() {
			ui.Text("线路测速").Style(widgets.Strong)
			ui.Spacer()
			a.button("刷新镜像列表", func() { a.run("更新镜像列表", a.refreshMirrors) })
			ui.PrimaryButton("全部线路测速").Disabled(a.busy).OnClick(func() { request("") })
		})
		ui.Text("测速使用已保存的网络设置，不会切换下载线路。测速记录不会随更新检查自动刷新。").Style(widgets.Muted)
		legacyTime := legacyProbeTime(a.cfg)
		if len(timings) == 0 {
			ui.Text("尚未测速").Style(widgets.Muted)
		} else {
			widgets.Row(func() {
				if a.cfg.TimingsAt.IsZero() {
					ui.Text("历史测速 · 时间未知").Style(widgets.Muted)
				} else {
					ui.Text("上次测速 · " + a.cfg.TimingsAt.Local().Format(time.DateTime)).Style(widgets.Muted)
				}
				ui.Spacer()
				_, summary := probeSummary(timings)
				ui.Text("当前记录 · " + strings.TrimPrefix(summary, "测速完成 · ")).Style(widgets.Muted)
			})
		}
		api := timings["api"]
		apiLabel := "官方 API · " + api.Latency(true)
		if !api.At.IsZero() && !api.At.Equal(a.cfg.TimingsAt) {
			apiLabel += " · " + api.At.Local().Format(time.DateTime)
		}
		ui.Text(apiLabel).Style(widgets.Strong)
		if len(timings) > 0 && a.probeQuota != "" {
			for line := range strings.SplitSeq(a.probeQuota, "\n") {
				ui.Text("测速时 · " + historicalProbeText(line)).Style(widgets.Muted)
			}
		}
		columns := func(total, rate, sample, raw, measured string) {
			ui.Text(total).Style(widgets.Muted, s.Width(76))
			ui.Text(rate).Style(widgets.Muted, s.Width(102))
			ui.Text(sample).Style(widgets.Muted, s.Width(88))
			ui.Text(raw).Style(widgets.Muted, s.Width(68))
			ui.Text(measured).Style(widgets.Muted, s.Width(90))
		}
		widgets.Row(func() {
			ui.Text("线路").Style(widgets.Strong, s.Basis(0), s.Grow(1))
			columns("附件耗时", "平均下载速率", "样本（字节）", "Raw", "测速时间")
			ui.Text("操作").Style(widgets.Muted, s.Width(78), s.TextAlign(s.Center))
		})
		for _, m := range append([]transport.Endpoint{{Name: transport.Only, Raw: true, Release: true}}, a.cfg.Mirrors...) {
			asset, hasAsset := timings[m.Name+"/release"]
			raw, hasRaw := timings[m.Name+"/raw"]
			label, measured := "测速", "—"
			if hasAsset || hasRaw {
				label, measured = "重新测速", "时间未知"
				at := asset.At
				if at.IsZero() {
					at = raw.At
				}
				if at.IsZero() {
					at = legacyTime
				}
				if !at.IsZero() {
					measured = at.Local().Format("01-02 15:04")
				}
			}
			widgets.Row(func() {
				ui.Text(m.Name).Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).Tooltip(m.Name + " " + m.Address)
				rate, sample := asset.Sample(m.Release)
				columns(asset.Latency(m.Release), rate, sample, raw.Latency(m.Raw), measured)
				ui.Button(label).Label(m.Name+" "+label).Disabled(a.busy).Style(widgets.Flat, s.Width(78), s.Padding(5, 4)).OnClick(func() { request(m.Name) })
			})
		}
		for _, reason := range probeFailures(timings, a.cfg.Mirrors) {
			ui.Text("测速时 · "+reason).Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(widgets.Red), s.Background(widgets.RedTint), s.Padding(8, 10), s.Radius(7))
		}
		ui.Text("速率按完整附件大小和总耗时计算，包含连接与校验时间。小文件测速仅供参考。").Style(widgets.Muted)
		ui.Text("版本和校验值始终来自官方。镜像只传输可校验的文件。").Style(widgets.Muted)
	})
}

// Recovery times in old measurements and session notices have no date.
var probeRetry = regexp.MustCompile(`，(请稍后重试|请在 \d\d:\d\d 后重试|\d\d:\d\d(:\d\d)? (恢复|重置|后重试)|\d+ 秒后重试)`)

func historicalProbeText(text string) string {
	return probeRetry.ReplaceAllString(text, "")
}

func (a *desktop) refreshMirrors(ctx context.Context, n *network) (func(), string, error) {
	b, err := n.metadata(ctx, "https://raw.githubusercontent.com/"+project+"/main/internal/network/mirrors.json")
	if err != nil {
		return nil, "", err
	}
	list, err := transport.ParseMirrors(b)
	if err != nil {
		return nil, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if err := storage.AtomicWrite(filepath.Join(platform.DataDir, "mirrors.json"), bytes.NewReader(b)); err != nil {
		return nil, "", err
	}
	return func() {
		c := a.cfg
		if !slices.Equal(list, c.Mirrors) {
			c.Timings = maps.Clone(c.Timings)
			for _, old := range c.Mirrors {
				if !slices.Contains(list, old) {
					delete(c.Timings, old.Name+"/release")
					delete(c.Timings, old.Name+"/raw")
				}
			}
			c.Mirrors = list
			if len(c.Timings) == 0 {
				c.ClearTimings()
			}
			if !a.save(c) {
				a.record("更新镜像列表", "失败", "无法保存更新后的测速记录")
				return
			}
			a.probeRevision.Set(a.probeRevision.Peek() + 1)
		}
		a.record("更新镜像列表", "成功", "镜像列表已更新")
	}, "", nil
}
