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
	return fmt.Sprintf("%d ms", time.Duration(ns).Milliseconds())
}

func probeColumns(total, first, quick, raw, deep, when, speed, success string) {
	cell := func(top, bottom string, width float32) {
		ui.Column().Style(s.Width(width), s.Gap(2)).Children(func() {
			ui.Text(top).Style(s.FontSize(13), s.SingleLine(true))
			ui.Text(bottom).Style(widgets.Muted, s.FontSize(12), s.SingleLine(true))
		})
	}
	cell(total, first, 76)
	cell(quick, raw, 98)
	cell(deep, when, 98)
	cell(speed, success, 98)
}

func deepCell(m transport.Measurement, enabled bool) (string, string) {
	if !enabled {
		return "—", "—"
	}
	if m.At.IsZero() {
		return "未深测", "—"
	}
	when := m.At.Local().Format("01-02 15:04")
	if m.Err != "" {
		return "失败", when
	}
	return m.BodyRate(), when
}

func probeTable(c transport.Settings, request func(string), busy *ui.Signal[bool]) {
	widgets.Row(func() {
		ui.Text("线路").Style(widgets.Strong, s.Basis(0), s.Grow(1))
		probeColumns("附件耗时", "首字节", "快测均速", "Raw 耗时", "深测速率", "深测时间", "实际均速", "24h 成功率")
		ui.Text("操作").Style(widgets.Muted, s.Width(130), s.TextAlign(s.Center))
	})
	legacy := legacyProbeTime(c)
	now := time.Now()
	row := func(m transport.Endpoint, name, source string) {
		official := m.Name == transport.Only || m.Name == transport.OfficialDirect
		asset, hasAsset := c.Timings[m.Name+"/release"]
		raw, hasRaw := c.Timings[m.Name+"/raw"]
		deep, hasDeep := c.Deep[m.Name]
		deepRate, deepAt := deepCell(deep, m.Release)
		good, attempts, bps := downloadStats(c, m.Name, now)
		rate, success := "—", "—"
		if bps > 0 {
			rate = transport.ByteSize(bps) + "/s"
		}
		if attempts > 0 {
			success = fmt.Sprintf("%.0f%% (%d/%d)", float64(good)*100/float64(attempts), good, attempts)
		}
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
				ui.Text(name).Style(s.Width(s.Fill), s.SingleLine(!official), s.FontSize(14)).Tooltip(source)
				if measured != "" {
					ui.Text(measured).Style(widgets.Muted, s.FontSize(12), s.SingleLine(true))
				}
			})
			probeColumns(asset.Latency(m.Release), phaseTime(asset.Phases.FirstByteNS), asset.AverageRate(), raw.Latency(m.Raw), deepRate, deepAt, rate, success)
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
				ui.Text(source).Style(s.TextColor(widgets.Blue), s.Width(s.Fill))
				if hasAsset {
					phaseDetails("附件", asset)
				}
				if hasRaw {
					phaseDetails("Raw", raw)
				}
				if asset.Phases != (transport.Phases{}) || raw.Phases != (transport.Phases{}) {
					ui.Text("首字节含跳转和建连，用时不能相加。「—」表示未观测到该阶段。").Style(widgets.Muted, s.Width(s.Fill))
				}
				if hasDeep {
					if deep.Err != "" {
						ui.Text("深度测速 · "+historicalProbeText(probeReason(deep.Err))).Style(s.TextColor(widgets.Red), s.Width(s.Fill))
					} else {
						ui.Text(fmt.Sprintf("深度测速 · 已读 %s · 首块后 %d 字节 / %s · %s", transport.ByteSize(deep.Bytes), deep.Phases.BodyBytes, phaseTime(deep.Phases.BodyNS), deepRate)).Style(s.Width(s.Fill))
					}
				}
				if v, ok := c.Downloads[m.Name]; ok {
					ui.Text(fmt.Sprintf("最近一次实际下载 · %s · 本次接收 %s · 总耗时 %s · 均速 %s", v.At.Local().Format(time.DateTime), transport.ByteSize(v.Bytes), v.Latency(true), v.AverageRate())).Style(s.Width(s.Fill), s.TextColor(widgets.Green))
				} else if !hasAsset && !hasRaw && !hasDeep && attempts == 0 {
					ui.Text("暂无记录。点击本行「测速」查看各阶段耗时。").Style(widgets.Muted)
				}
			})
		})
	}
	if proxyEnabled(c) {
		row(transport.Endpoint{Name: transport.OfficialDirect, Release: true, Raw: true}, transport.OfficialDirect, "GitHub 官方 · 不使用管理器代理和令牌 · 仅测速")
	}
	row(transport.Endpoint{Name: transport.Only, Release: true, Raw: true}, officialLabel(c), "GitHub 官方 · "+probePath(c)+" · 已保存的网络设置")
	for i, m := range c.Mirrors {
		u, _ := url.Parse(m.Address)
		row(m, probeMirrorLabel(m.Name, i), "第三方下载镜像 · "+u.Host+" · "+probePath(c))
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
		ui.Text(fmt.Sprintf("完整附件 %d 字节 · 总耗时 %s · 快测均速 %s", v.Bytes, v.Latency(true), v.AverageRate())).Style(widgets.Muted, s.Width(s.Fill))
	}
}
