package main

import (
	_ "embed"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/icon.png
var logoPNG []byte
var logo, _ = ui.DecodeBitmap(logoPNG)

const follow = "跟随系统"

var pages = []string{"MOD 管理", "加载器与依赖", "备份与还原", "数据源", "网络设置", "操作日志", "设置"}
var glyphs = map[string]string{
	pages[0]:             "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
	pages[1]:             "M2 7l10-5 10 5-10 5z M2 12l10 5 10-5M2 17l10 5 10-5",
	pages[2]:             "M3 10a9 9 0 1 1 1 7M3 4v6h6M12 7v6l4 2",
	pages[3]:             "M3 6a9 3 0 1 1 18 0a9 3 0 1 1-18 0M3 6v12c0 4 18 4 18 0V6M3 12c0 4 18 4 18 0",
	pages[4]:             "M2 12a10 10 0 1 1 20 0a10 10 0 1 1-20 0M8 12a4 10 0 1 0 8 0a4 10 0 1 0-8 0M2 12h20",
	pages[5]:             "M5 2h14v20H5zM9 7h6M9 12h6M9 17h4",
	pages[6]:             "M3 6h9m4 0h5M3 18h5m4 0h9M12 6a2 2 0 1 0 4 0a2 2 0 1 0-4 0M8 18a2 2 0 1 0 4 0a2 2 0 1 0-4 0",
	"folder":             "M2 6v13a1 1 0 0 0 1 1h18a1 1 0 0 0 1-1V8H11L8 4H3a1 1 0 0 0-1 1zM3 10h18",
	"refresh":            "M4 10a8 8 0 0 1 14-4l2 3M20 4v5h-5M20 14a8 8 0 0 1-14 4l-2-3M4 20v-5h5",
	"dynamic_teams":      "M5 8a4 4 0 1 1 8 0a4 4 0 1 1-8 0M2 20c0-8 14-8 14 0M16 4c5 1 5 7 0 8M18 15q4 1 4 5",
	"defilade_optimizer": "M3 18a10 10 0 1 1 18 0zM12 15l5-6M6 12l1 1M12 8V6",
	"battle_reports":     "M4 3h16v18H4zM8 17v-4M12 17V7M16 17v-7",
	"safe":               "M12 2l9 4v6q0 6-9 10-9-4-9-10V6zM8 12l3 3 5-6",
	"trash":              "M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7M14 10v7",
	"more":               "M4 12h.1M12 12h.1M20 12h.1",
}
var icons = func() map[string]*ui.SVG {
	out := map[string]*ui.SVG{}
	for key, d := range glyphs {
		out[key] = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="none" stroke="black" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" d="` + d + `"/></svg>`))
	}
	return out
}()
var (
	blue       = s.LightDark(s.Hex("#145bc6"), s.Hex("#8ac4ff"))
	blueTint   = s.LightDark(s.Hex("#e4efff"), s.Hex("#203958"))
	green      = s.LightDark(s.Hex("#06734d"), s.Hex("#68e0aa"))
	greenTint  = s.LightDark(s.Hex("#def7ed"), s.Hex("#153d35"))
	amber      = s.LightDark(s.Hex("#965106"), s.Hex("#ffd08a"))
	amberTint  = s.LightDark(s.Hex("#fff0d1"), s.Hex("#4b331a"))
	red        = s.LightDark(s.Hex("#b32737"), s.Hex("#ff99a3"))
	redTint    = s.LightDark(s.Hex("#fff0f1"), s.Hex("#45202b"))
	violet     = s.LightDark(s.Hex("#6643bd"), s.Hex("#c9b2ff"))
	purpleTint = s.LightDark(s.Hex("#eee9ff"), s.Hex("#392d53"))
	panel      = s.LightDark(s.Hex("#ffffff"), s.Hex("#202632"))
	rail       = s.LightDark(s.Hex("#f0f4fa"), s.Hex("#151b25"))
	canvas     = s.LightDark(s.Hex("#f8fafd"), s.Hex("#10151d"))
	muted      = s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
	strong     = s.Of(s.FontSize(16), s.FontWeight(s.Semibold))
	card       = s.Of(s.Background(panel), s.BorderColor(s.Palette.Border), s.BorderWidth(1), s.Padding(16), s.Gap(12), s.Radius(12), s.Width(s.Fill))
	flat       = s.Of(s.BorderWidth(0), s.Background(s.RGBA(0, 0, 0, 0)), s.Hover(s.Background(blueTint)), s.TextColor(blue), s.Radius(7), s.Gap(8), s.Padding(8, 11))
)

func (a *desktop) theme(name string) {
	light, dark := *ui.LightTheme(), *ui.DarkTheme()
	for _, t := range []*ui.Theme{&light, &dark} {
		t.Accent = s.Hex("#1763ce")
		t.AccentHover = s.Hex("#1456b9")
		t.AccentPressed = s.Hex("#124999")
		t.AccentText = s.Hex("#ffffff")
		t.Radius = 7
	}
	switch name {
	case "浅色":
		a.host.SetTheme(&light)
	case "深色":
		a.host.SetTheme(&dark)
	default:
		a.host.SetTheme(nil)
		a.host.SetThemes(&light, &dark)
	}
}
func row(view func()) { ui.Row().Style(s.Gap(10), s.Width(s.Fill)).Children(view) }
func icon(key string) {
	g := icons[key]
	if g == nil {
		g = icons[pages[0]]
	}
	ui.Icon(g).Style(s.Width(19), s.Height(19))
}
func tile(key string, fg, bg s.Color) {
	ui.Box().Style(s.Width(42), s.Height(42), s.Align(s.Center), s.Justify(s.Center), s.TextColor(fg), s.Background(bg), s.Radius(11)).Children(func() { icon(key) })
}
func badge(text string, fg, bg s.Color) {
	ui.Text(text).Style(s.TextColor(fg), s.Background(bg), s.Padding(4, 10), s.FontSize(12), s.FontWeight(s.Medium), s.Radius(14), s.NoWrap(true))
}
func (a *desktop) button(label string, fn func()) { ui.Button(label).Disabled(a.busy).OnClick(fn) }
func fold(title string, view func()) {
	open := ui.NewSignal(false)
	ui.Button(func() string {
		if open.Get() {
			return "⌄  " + title
		}
		return "›  " + title
	}).Style(flat, s.Justify(s.Start)).OnClick(func() { open.Set(!open.Peek()) })
	ui.Show(open, view)
}
