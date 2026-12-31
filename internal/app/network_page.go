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
	"path/filepath"
	"regexp"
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
	save := func() bool {
		c, ok := draft(form(), false)
		if !ok {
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
			c.ClearTimings()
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
			ui.PrimaryButton("保存设置").Disabled(a.busy).OnClick(func() { save() })
			a.button("保存并测速", func() {
				if !save() {
					return
				}
				a.run("线路测速", a.measureRoutes)
			})
			if a.cfg.Strategy != transport.Only {
				a.button("刷新镜像列表", a.refreshMirrors)
			}
		})
	})
	ui.Column().Style(widgets.Card).Children(func() {
		timings := a.cfg.Timings
		if len(timings) == 0 {
			ui.Text("尚未测速").Style(widgets.Strong)
		} else {
			widgets.Row(func() {
				if a.cfg.TimingsAt.IsZero() {
					ui.Text("历史测速 · 时间未知").Style(widgets.Strong)
				} else {
					ui.Text("上次测速 · " + a.cfg.TimingsAt.Local().Format(time.DateTime)).Style(widgets.Strong)
				}
				ui.Spacer()
				_, summary := probeSummary(timings)
				ui.Text(summary).Style(widgets.Muted)
			})
			for _, reason := range probeFailures(timings, a.cfg.Mirrors) {
				ui.Text("测速时 · "+reason).Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(widgets.Red), s.Background(widgets.RedTint), s.Padding(8, 10), s.Radius(7))
			}
			ui.Text("测速记录不会随更新检查自动刷新。点击「保存并测速」可重新测试。").Style(widgets.Muted)
		}
		ui.Text("官方 API · " + timings["api"].Latency(true)).Style(widgets.Strong)
		if len(timings) > 0 && a.probeQuota != "" {
			for line := range strings.SplitSeq(a.probeQuota, "\n") {
				ui.Text("测速时 · " + historicalProbeText(line)).Style(widgets.Muted)
			}
		}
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

func (a *desktop) measureRoutes(ctx context.Context, n *network) (func(), string, error) {
	res := n.measure(ctx, routeName(n.cfg.Strategy) != transport.Only)
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	completed := time.Now()
	notices := n.notices()
	if n.probeDetail != "" {
		notices = append(notices, n.probeDetail)
	}
	quota := strings.TrimSpace(strings.Join(notices, "\n") + "\n" + n.quotaText())
	return func() {
		c := a.cfg
		c.Timings, c.TimingsAt = res, completed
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
			summary = probeFailureSummary(probeFailures(res, c.Mirrors)) + " · " + summary
		}
		if len(notices) > 0 {
			if level == "成功" {
				level = "提示"
			}
			summary += "；" + strings.Join(notices, "；")
		}
		a.record("线路测速", level, summary)
	}, "", nil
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
			c.ClearTimings()
			if a.save(c) {
				a.probeQuota = ""
				a.invalidate()
			}
		}, "镜像列表已更新", nil
	})
}
