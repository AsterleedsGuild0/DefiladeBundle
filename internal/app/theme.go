package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
func (a *desktop) button(label string, fn func()) { ui.Button(label).Disabled(a.busy).OnClick(fn) }
