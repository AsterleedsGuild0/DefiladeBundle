package app

import (
	"testing"

	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
)

func TestUpdateActionsByPage(t *testing.T) {
	a := newDesktop(defaultSettings())
	tt := ui.NewTester(a.view, 940, 640)
	for i, page := range widgets.Pages {
		a.page.Set(page)
		tt.Frame()
		for label, want := range map[string]bool{"检查更新": i == 0 || i == 1, "刷新数据源": i == 3, "检查新版": true} {
			box, ok := tt.Find(label)
			if ok != want || ok && (box.W <= 0 || box.X < 0 || box.X+box.W > 940) {
				t.Fatalf("%s: %s visible=%v bounds=%v", page, label, ok, box)
			}
		}
	}
	must(t, tt.Click(widgets.Pages[0]))
	a.preview.Set(&confirmation{title: "安装预览"})
	tt.Frame()
	if !tt.HasText("确认执行") || tt.HasText("检查新版") || tt.HasText("检查更新") || tt.HasText("导入目录") {
		t.Fatal("preview should replace update and import controls")
	}
}

func TestDevelopmentManagerComparison(t *testing.T) {
	old := version
	defer func() { version = old }()
	version = "v2.3.0-dev.61fd53b4"
	a := newDesktop(defaultSettings())
	tt := ui.NewTester(func() { ui.Column().Children(a.settingsPage) }, 940, 640)
	a.update = managerRelease(storage.Digest([]byte("fixture")))
	a.managerRevision.Set(a.managerRevision.Peek() + 1)
	tt.Frame()
	if !tt.HasText("检查新版") || !tt.HasText("最新正式版：v2.4.0。当前构建不支持自动更新。") || tt.HasText("下载 v2.4.0") {
		t.Fatal("development builds should allow comparing stable versions without offering installation")
	}
}
