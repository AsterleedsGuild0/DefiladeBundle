package app

import (
	"fmt"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"net/url"
	"strings"
	"time"
)

func probePath(c transport.Settings) string {
	switch c.Mode {
	case transport.Custom:
		scheme, _, _ := strings.Cut(c.Proxy, "://")
		switch scheme {
		case "http", "https", "socks5", "socks5h":
			return strings.ToUpper(scheme) + " 代理"
		}
		return "自定义代理"
	case transport.System:
		return "系统代理（按规则）"
	default:
		return "直连"
	}
}

func phaseTime(ns int64) string {
	if ns <= 0 {
		return "—"
	}
	if ns < int64(time.Millisecond) {
		return "<1 ms"
	}
	return fmt.Sprintf("%d ms", time.Duration(ns).Round(time.Millisecond).Milliseconds())
}

func probeColumns(total, first, body, rate, raw string) {
	ui.Text(total).Style(widgets.Muted, s.Width(71))
	ui.Text(first).Style(widgets.Muted, s.Width(70))
	ui.Text(body).Style(widgets.Muted, s.Width(70))
	ui.Text(rate).Style(widgets.Muted, s.Width(100))
	ui.Text(raw).Style(widgets.Muted, s.Width(66))
}

func probeTable(c transport.Settings, request func(string), busy *ui.Signal[bool]) {
	widgets.Row(func() {
		ui.Text("线路").Style(widgets.Strong, s.Basis(0), s.Grow(1))
		probeColumns("附件总耗时", "首字节", "正文接收", "正文速率", "Raw")
		ui.Text("操作").Style(widgets.Muted, s.Width(130), s.TextAlign(s.Center))
	})
	legacy := legacyProbeTime(c)
	row := func(m transport.Endpoint, name, source string) {
		asset, hasAsset := c.Timings[m.Name+"/release"]
		raw, hasRaw := c.Timings[m.Name+"/raw"]
		label := "测速"
		var measured string
		if hasAsset || hasRaw {
			label, measured = "重新测速", "时间未知"
			at := asset.At
			if at.IsZero() {
				at = raw.At
			}
			if at.IsZero() {
				at = legacy
			}
			if !at.IsZero() {
				measured = at.Local().Format("01-02 15:04")
			}
		}
		open := ui.NewSignal(false)
		widgets.Row(func() {
			ui.Column().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(name).Style(s.Width(s.Fill), s.SingleLine(true)).Tooltip(source)
				if measured != "" {
					ui.Text(measured).Style(widgets.Muted, s.FontSize(12), s.SingleLine(true))
				}
			})
			probeColumns(asset.Latency(m.Release), phaseTime(asset.Phases.FirstByteNS), phaseTime(asset.Phases.ReadNS), asset.BodyRate(), raw.Latency(m.Raw))
			ui.Button(func() string {
				if open.Get() {
					return "收起"
				}
				return "详情"
			}).Label(name+" 详情").Style(widgets.Flat, s.Width(46), s.Padding(5, 2)).OnClick(func() { open.Set(!open.Peek()) })
			ui.Button(label).Label(name+" "+label).Disabled(busy).Style(widgets.Flat, s.Width(74), s.Padding(5, 4)).OnClick(func() { request(m.Name) })
		})
		ui.Dynamic(func() {
			if !open.Get() {
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(7), s.Radius(8), s.Background(widgets.Canvas)).Children(func() {
				ui.Text(source+" · "+probePath(c)).Style(s.TextColor(widgets.Blue), s.Width(s.Fill))
				if hasAsset {
					phaseDetails("附件", asset)
				}
				if hasRaw {
					phaseDetails("Raw", raw)
				}
				if asset.Phases != (transport.Phases{}) || raw.Phases != (transport.Phases{}) {
					ui.Text("首字节含跳转和建连，用时不能相加。「—」表示未观测到该阶段。").Style(widgets.Muted, s.Width(s.Fill))
				}
				if v, ok := c.Downloads[m.Name]; ok {
					ui.Text(fmt.Sprintf("最近一次实际下载 · %s · 本次接收 %s · 总耗时 %s · 正文速率 %s", v.At.Local().Format(time.DateTime), transport.ByteSize(v.Bytes), v.Latency(true), v.BodyRate())).Style(s.Width(s.Fill), s.TextColor(widgets.Green))
				} else if !hasAsset && !hasRaw {
					ui.Text("暂无记录。点击本行「测速」查看各阶段耗时。").Style(widgets.Muted)
				}
			})
		})
	}
	row(transport.Endpoint{Name: transport.Only, Release: true, Raw: true}, transport.Only, "GitHub 官方 · 不经过第三方下载镜像")
	for i, m := range c.Mirrors {
		u, _ := url.Parse(m.Address)
		row(m, probeMirrorLabel(m.Name, i), "第三方下载镜像 · "+u.Host)
	}
}

func phaseDetails(kind string, v transport.Measurement) {
	if v.Err != "" {
		ui.Text(kind+" · "+historicalProbeText(probeReason(v.Err))).Style(widgets.Muted, s.TextColor(widgets.Red), s.Width(s.Fill))
		return
	}
	p := v.Phases
	if p == (transport.Phases{}) {
		ui.Text(kind + " · 旧记录没有分段计时，请重新测速。").Style(widgets.Muted)
		return
	}
	ui.Text(fmt.Sprintf("%s · %s · 新建连接 %d 次 · 复用 %d 次 · 重定向 %d 次（%s）", kind, p.Protocol, p.NewConns, p.ReusedConns, p.Redirects, phaseTime(p.RedirectNS))).Style(s.Width(s.Fill))
	tls := phaseTime(p.TLSNS)
	if p.TLSUnmeasured {
		tls = "未单列"
	}
	ui.Text(fmt.Sprintf("连接准备 %s（含 DNS %s、TLS %s） · 首字节 %s · 正文接收 %s", phaseTime(p.ConnNS), phaseTime(p.DNSNS), tls, phaseTime(p.FirstByteNS), phaseTime(p.ReadNS))).Style(widgets.Muted, s.Width(s.Fill))
	if v.Bytes > 0 {
		window := "一次读完，无法估算速率"
		if p.BodyBytes > 0 {
			window = fmt.Sprintf("首块后 %d 字节 / %s · 正文速率 %s", p.BodyBytes, phaseTime(p.BodyNS), v.BodyRate())
		}
		ui.Text(fmt.Sprintf("样本 %d 字节 · %s", v.Bytes, window)).Style(widgets.Muted, s.Width(s.Fill))
	}
}

func comparisonPanel(path string, pair *transport.RouteComparison) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(7), s.Radius(8), s.Background(widgets.Canvas)).Children(func() {
		ui.Text("官方附件对照 · " + pair.Configured.At.Local().Format(time.DateTime) + " · 不参与选路").Style(widgets.Muted)
		line := func(label string, v transport.Measurement) {
			if v.Err != "" {
				ui.Text(label+" · "+historicalProbeText(probeReason(v.Err))).Style(s.TextColor(widgets.Red), s.Width(s.Fill))
				return
			}
			ui.Text(fmt.Sprintf("%s · 总耗时 %s · 首字节 %s · 正文接收 %s · 正文速率 %s", label, v.Latency(true), phaseTime(v.Phases.FirstByteNS), phaseTime(v.Phases.ReadNS), v.BodyRate())).Style(s.Width(s.Fill))
		}
		line(path, pair.Configured)
		line("直连", pair.Direct)
	})
}
