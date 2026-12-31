package app

import (
	"context"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	recoverAction = "恢复上次操作"
	restore       = "恢复原版游戏"
	removeMods    = "仅卸载所有 MOD"
)

type backupInfo struct {
	Riptide                         riptideInfo
	Title, Detail, Date, Size       string
	Ready, Pending, Legacy, Blocked bool
}

func pendingGame(s state) bool { return s.Root != "" && pending(s.Root) }
func inspectBackup(s state, d loader) backupInfo {
	if s.Root == "" {
		return backupInfo{Title: "尚未选择游戏"}
	}
	if pendingGame(s) {
		return backupInfo{Title: "上次操作未完成", Detail: "先恢复上次操作，再继续安装或卸载。", Pending: true}
	}
	if s.Generation == 0 && hasLegacy(s.Root) {
		return backupInfo{Title: "检测到旧版整合包", Detail: "核对历史版本、插件和原版备份后，自动接管并清理已验证的旧记录。", Legacy: true}
	}
	info := backupInfo{Riptide: inspectRiptide(s.Root)}
	if len(s.Components) == 0 {
		info.Title, info.Detail = "尚未安装受管 MOD", "无需还原。"
		if len(s.Files) > 0 {
			info.Title, info.Detail = "仅剩个人配置", "加载器已移除，可以清理剩余的受管配置。"
		}
		return info
	}
	info.Title, info.Blocked = "原版备份校验失败", true
	var total int64
	for h := range originals(s) {
		f, e := verified(s.Root, h)
		if e != nil {
			info.Detail = e.Error() + "。请保留现有文件，不要覆盖备份。"
			return info
		}
		st, e := os.Stat(f)
		if e != nil {
			info.Detail = e.Error()
			return info
		}
		total += st.Size()
		if info.Date == "" || h == s.Files[platform.DLL].Original {
			info.Date = st.ModTime().Format("2006-01-02 15:04")
		}
	}
	info.Size = transport.ByteSize(total)
	if h, e := platform.Current(s.Root, platform.DLL); s.Revision > 0 && (e != nil || h != s.expected(platform.DLL)) {
		info.Title = "游戏 DLL 已改变"
		info.Detail = "无法确认来源，已阻止还原。请检查 Steam 更新。"
		if slices.Contains(d.Originals, h) {
			info.Detail = "检测到 Steam 原版，请在加载器页面选择修复以重新建立备份。"
		}
		return info
	}
	if s.SENeedsOriginal {
		info.Title = "DefiladeSE 缺少原版备份"
		info.Detail = errSEBackup.Error()
		return info
	}
	if e := checkSEPlugins(s); e != nil {
		info.Title = "DefiladeSE 插件检查失败"
		info.Detail = e.Error()
		return info
	}
	if e := checkPlugins(s); s.Revision > 0 && e != nil {
		info.Title = "存在未受管的 DFL 插件"
		info.Detail = e.Error()
		return info
	}
	if e := integrityWithoutBackup(s); e != nil {
		info.Title = "受管文件有变化"
		info.Detail = e.Error()
		return info
	}
	info.Title = "加载器备份校验通过"
	info.Detail = "原件与受管文件校验通过，可以还原。"
	info.Ready = true
	info.Blocked = false
	return info
}
func (a *desktop) inspect() {
	a.discoverMods()
	s, d := a.local, a.dfl
	a.health.Set(backupInfo{Title: "正在检查备份…", Blocked: true})
	go func() {
		info := inspectBackup(s, d)
		a.host.Post(func() {
			if a.local.Root == s.Root && a.local.Generation == s.Generation {
				a.health.Set(info)
			}
		})
	}()
}
func (a *desktop) autoMigrate() {
	s := a.local
	d, _ := parseLoader(resources.Baseline)
	a.run("接管旧整合包", func(ctx context.Context, n *network) (func(), string, error) {
		p, e := n.build(ctx, s, migrate, nil, nil, d, false)
		if e == nil {
			e = p.commit(ctx, n.progress)
		}
		next, err := readState(s.Root)
		if err != nil {
			return nil, "", err
		}
		return func() {
			a.local = next
			a.inspect()
			a.invalidate()
			if e != nil {
				a.page.Set(widgets.Pages[2])
				return
			}
			if a.cfg.CheckUpdates {
				a.refreshStartup()
			}
		}, fmt.Sprintf("已接管 DFL 和 %d 个 MOD，已清理核实的旧版记录", max(0, len(next.Components)-1)), e
	})
}
func (p *plan) summary() string {
	var removed, installed, restored, other []string
	for _, id := range slices.Sorted(maps.Keys(p.old.Components)) {
		if _, ok := p.next.Components[id]; !ok {
			removed = append(removed, p.old.Components[id].Name)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.next.Components)) {
		if c := p.next.Components[id]; p.old.Components[id] != c {
			label := c.Name + " " + c.Version
			if !kinds.IsCore(id) {
				label += " · " + kinds.Category(id)
				meta := p.next.Details[id]
				if meta.Author != "" {
					label += " · " + meta.Author
				}
				if len(meta.Depends) > 0 {
					label += " · 依赖 " + strings.Join(meta.Depends, ", ")
				}
			}
			installed = append(installed, label)
		}
	}
	for _, c := range p.changes {
		if c.After != "" && c.After == p.old.Files[c.Path].Original {
			if c.Path == platform.DLL {
				restored = append(restored, "原版游戏 DLL")
			} else {
				restored = append(restored, c.Path)
			}
		}
		if c.After == "" && c.Path == teamsConfig {
			removed = append(removed, "多人扩容个人配置（含修改）")
		}
	}
	var lines []string
	for _, id := range []string{kinds.Hid, kinds.Trainer} {
		if p.next.Components[id].Version != "" && p.old.Disabled[id] != p.next.Disabled[id] {
			action := "启用"
			if p.next.Disabled[id] {
				action = "停用"
			}
			lines = append(lines, action+standalone[id].name+" · "+standalone[id].loader)
		}
	}
	for _, id := range []string{kinds.DFL, kinds.SE} {
		if p.next.Components[id].Version == "" {
			continue
		}
		if p.next.Disabled[id] {
			lines = append(lines, kinds.Category(id)+" 已停用，插件不会加载")
		} else if p.old.Disabled[id] {
			lines = append(lines, "启用 "+kinds.Category(id))
		}
	}
	if f := p.next.Files[seDLL]; f.ID == kinds.SE && p.old.Files[seDLL].ID == "" {
		if f.Original != "" {
			lines = append(lines, "将备份并替换现有 Sentry DLL。若已手动安装其他加载器，请取消并先还原原件。")
		} else {
			lines = append(lines, "未发现原有 Sentry DLL，卸载时将移除新增 DLL。")
		}
	}
	for _, group := range []struct {
		name   string
		values []string
	}{{"安装或更新", installed}, {"移除", removed}, {"恢复", restored}, {"保留", p.kept}} {
		if len(group.values) > 0 {
			lines = append(lines, group.name+"    "+strings.Join(group.values, "、"))
		}
	}
	if len(p.changes) > 0 && len(installed)+len(removed)+len(restored) == 0 && maps.Equal(p.old.Disabled, p.next.Disabled) {
		for _, c := range p.changes {
			other = append(other, c.Path)
		}
		lines = append(lines, fmt.Sprintf("修复 %d 个受管文件", len(other)))
	}
	lines = append(lines, "不影响其他 DLL 注入器、游戏存档和玩家战报。")
	return strings.Join(lines, "\n\n")
}

type event struct{ Time, Task, Level, Message string }

func (a *desktop) record(task, level, msg string) {
	if msg == "" {
		return
	}
	a.status.Set(msg)
	events := a.activity.Peek()
	line := event{time.Now().Format("15:04:05"), task, level, privateURL.ReplaceAllString(msg, "[URL]")}
	a.activity.Set(append([]event{line}, events[:min(199, len(events))]...))
	logEvent(level + "  " + task + "  " + msg)
}
