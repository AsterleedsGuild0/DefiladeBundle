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
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type networkForm struct {
	mode, proxy, user, password, timeout, strategy, token string
}

func (f networkForm) settings(c transport.Settings, anonymous bool) (transport.Settings, error) {
	c.Token = ""
	if !anonymous {
		c.Token = strings.TrimSpace(f.token)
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

func testConnection(ctx context.Context, n *network) (func(), string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", platform.Manager+"/"+version)
	client := *n.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, err := n.send(ctx, &client, req)
	if err != nil {
		return nil, "", err
	}
	defer r.Body.Close()
	if !githubAPIChain(r.Request) {
		return nil, "", errors.New("未收到 GitHub 官方 API 的响应，请检查网络或代理设置")
	}
	switch r.StatusCode {
	case http.StatusOK:
		return nil, "匿名连接成功 · api.github.com · " + r.Proto, nil
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		return nil, "GitHub API 可达；" + n.refused(r, false).Error(), nil
	default:
		return nil, "", n.refused(r, false)
	}
}

func (a *desktop) networkPage() {
	timeout := ui.NewSignal(strconv.Itoa(int(a.cfg.Timeout() / time.Second)))
	mode, addr, user, password, strategy := ui.NewSignal(a.cfg.Mode), ui.NewSignal(a.cfg.Proxy), ui.NewSignal(a.cfg.User), ui.NewSignal(a.cfg.Password), ui.NewSignal(a.cfg.Strategy)
	token := ui.NewSignal(a.cfg.Token)
	type verification struct {
		form    networkForm
		message string
	}
	result := ui.NewSignal(verification{})
	proxyCheck := ui.NewSignal(0)
	form := func() networkForm {
		return networkForm{mode.Get(), addr.Get(), user.Get(), password.Get(), timeout.Get(), strategy.Get(), token.Get()}
	}
	draft := func(f networkForm, anonymous bool) (transport.Settings, bool) {
		proxyCheck.Set(proxyCheck.Peek() + 1)
		c, err := f.settings(a.cfg, anonymous)
		if err != nil {
			a.record("网络设置", "提示", err.Error())
			return c, false
		}
		return c, true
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
			v := verification{f, msg}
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
			a.button("测试连接", func() {
				if c, ok := draft(form(), true); ok {
					a.runWith(c, "测试连接", testConnection)
				}
			})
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
				if v := result.Get(); v.form == form() {
					msg = "上次验证 · " + v.message
				}
				ui.Text(msg).Style(widgets.Muted)
			}
		})
		ui.Text("测试连接使用匿名请求。测试和验证均使用当前设置，不会保存。公开仓库无需额外权限；保存后令牌存入系统密钥库，只发给 api.github.com。").Style(widgets.Muted)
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
		} else if a.cfg.TimingsAt.IsZero() {
			ui.Text("历史测速 · 时间未知").Style(widgets.Strong)
		} else {
			ui.Text("上次测速 · " + a.cfg.TimingsAt.Local().Format(time.DateTime)).Style(widgets.Strong)
		}
		ui.Text("下方记录仅反映测速时的情况，不会随更新检查自动刷新。点击「保存并测速」可重新测试。").Style(widgets.Muted)
		api := timings["api"]
		widgets.Row(func() {
			ui.Text("官方 API · " + api.Latency(true)).Style(widgets.Strong)
			ui.Spacer()
			if len(timings) > 0 {
				_, summary := probeSummary(timings)
				ui.Text(summary).Style(widgets.Muted)
			}
		})
		if len(timings) > 0 && a.probeQuota != "" {
			for line := range strings.SplitSeq(a.probeQuota, "\n") {
				ui.Text("测速时 · " + historicalProbeText(line)).Style(widgets.Muted)
			}
		}
		failure := func(label string, v transport.Measurement) {
			if v.Err != "" {
				ui.Text("测速时 · " + label + "：" + historicalProbeText(probeReason(v.Err))).Style(widgets.Muted)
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
