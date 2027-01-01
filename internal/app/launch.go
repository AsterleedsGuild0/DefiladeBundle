package app

import (
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	"github.com/egoist/mygo"
	"os/exec"
	"path/filepath"
	"runtime"
)

const unsupportedLaunch = "Linux 暂不支持直接启动非 Steam 游戏"

func (a *desktop) launchHint() string {
	if platform.SteamInstall(a.local.Root, a.games) {
		return "通过 Steam 启动游戏"
	}
	if runtime.GOOS != "windows" {
		return unsupportedLaunch
	}
	return "直接启动 " + platform.Executable
}

func (a *desktop) launchGame() {
	root, e := platform.Path(a.local.Root)
	if e != nil {
		a.notify(e.Error())
		return
	}
	unlock, e := platform.LockGame(root)
	if e != nil {
		a.notify("无法锁定游戏目录：" + e.Error())
		return
	}
	defer unlock()
	if pending(root) {
		a.notify("上次操作中断，请先恢复上次操作")
		return
	}
	running, e := platform.Running()
	if e != nil {
		a.notify("无法检测游戏进程：" + e.Error())
		return
	}
	if running {
		a.notify("游戏已在运行")
		return
	}
	a.notify(startGame(root, platform.SteamInstall(root, a.games), runtime.GOOS, mygo.Shell.OpenExternal))
}

func startGame(root string, steam bool, system string, open func(string) error) string {
	if steam {
		if e := open("steam://rungameid/" + platform.SteamApp); e != nil {
			return fmt.Sprintf("无法调用 Steam：%v", e)
		}
		return "已向 Steam 发送启动请求"
	}
	if system != "windows" {
		return unsupportedLaunch
	}
	cmd := exec.Command(filepath.Join(root, platform.Executable))
	cmd.Dir = root
	if e := cmd.Start(); e != nil {
		return "启动游戏失败：" + e.Error()
	}
	go cmd.Wait()
	return "已启动游戏"
}
