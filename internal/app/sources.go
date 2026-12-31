package app

import (
	"context"
	"fmt"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"slices"
	"strings"
)

func (a *desktop) trustSource(old, addr string) bool {
	detail := "此源未经社区平台审核，作者可随时更改内容。MOD 可执行脚本并读写本机文件。请核对地址，仅继续使用你信任的来源。\n"
	if old != "" && old != addr {
		detail += "原地址：" + old + "\n"
	}
	detail += "地址：" + addr
	result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Type: mygo.MessageWarning, Message: "信任这个自定义数据源？", Detail: detail, Buttons: []string{"取消", "我了解风险，继续"}, CancelButton: 0, DefaultButton: 0})
	return err == nil && result.Button == 1
}
func (a *desktop) sources() {
	list := a.cfg.Sources
	input := ui.NewSignal("")
	alias := ui.NewSignal("")
	edit := -1
	save := func(next []transport.Endpoint) {
		c := a.cfg
		c.Sources = next
		if a.save(c) {
			for id, it := range a.items {
				if storage.ValidHash(it.Mod.Source) {
					delete(a.items, id)
				}
			}
			a.invalidate()
			a.refreshSources()
		}
	}
	authorize := func(next []transport.Endpoint, index int, old string) {
		entry := &next[index]
		a.run("检查外部源", func(ctx context.Context, n *network) (func(), string, error) {
			if !a.trustSource(old, entry.Address) {
				return nil, "已取消", nil
			}
			src, e := n.source(ctx, entry.Address)
			if e != nil {
				return nil, "", e
			}
			entry.Consent = entry.ConsentKey()
			return func() { save(next) }, "已确认 " + src.Name, nil
		})
	}
	ui.Row().Style(widgets.Card).Children(func() {
		widgets.Tile(widgets.Pages[3], widgets.Blue, widgets.BlueTint)
		ui.Column().Style(s.Gap(5)).Children(func() {
			ui.Text("内置数据源").Style(widgets.Strong)
			ui.Text("多人扩容、性能优化、战报分析、汉化补丁、单人训练器（手动下载）").Style(widgets.Muted)
		})
		ui.Spacer()
		widgets.Badge(fmt.Sprintf("内置  ·  %d 个 MOD", len(builtins)), widgets.Blue, widgets.BlueTint)
	})
	ui.Row().Style(widgets.Card).Children(func() {
		ui.Text(community).Style(widgets.Strong)
		status := a.sourceInfo[registrySource]
		if !registryConfigured() {
			status = "此构建未配置社区源"
		} else if a.cfg.RegistryDisabled {
			status = "已停用"
		} else if status == "" {
			status = "待检测"
		}
		ui.Text(status).Style(widgets.Muted, s.Grow(1), s.SingleLine(true)).Tooltip(status)
		if registryConfigured() {
			label := "停用社区源"
			if a.cfg.RegistryDisabled {
				label = "启用社区源"
			}
			a.button(label, func() {
				cfg := a.cfg
				cfg.RegistryDisabled = !cfg.RegistryDisabled
				if a.save(cfg) {
					for id, it := range a.items {
						if it.Registry != nil {
							delete(a.items, id)
						}
					}
					a.invalidate()
					a.refreshSources()
				}
			})
		}
	})
	ui.Column().Style(widgets.Card).Children(func() {
		widgets.Row(func() {
			ui.Text("第三方数据源").Style(widgets.Strong)
			ui.Spacer()
			a.button("复制聚合源模板", func() {
				mygo.Clipboard.WriteText(sourceTemplate)
				a.notify("已复制 DFL 和 SE 聚合源 JSON 模板")
			})
		})
		ui.TextInput(alias).Placeholder("自定义名称（可选，默认使用清单名称）")
		widgets.Row(func() {
			ui.TextInput(input).Placeholder("GitHub 用户/仓库、HTTPS 地址或本地 JSON").Style(s.Grow(1))
			a.button("浏览", func() {
				paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: "选择 MOD 数据源 JSON"})
				if e != nil {
					a.notify(e.Error())
				} else if len(paths) > 0 {
					input.Set(paths[0])
				}
			})
			a.button("添加 / 保存", func() {
				addr, err := sourceAddress(input.Peek())
				if err != nil {
					a.notify(err.Error())
					return
				}
				entry := transport.Endpoint{Address: addr, Name: strings.TrimSpace(alias.Peek())}
				for j, old := range list {
					if j != edit && old.Address == addr {
						a.notify("数据源已存在")
						return
					}
				}
				next := slices.Clone(list)
				if edit < 0 {
					authorize(append(next, entry), len(next), "")
					return
				}
				if next[edit].Address == addr {
					next[edit].Name = entry.Name
					save(next)
					return
				}
				entry.Disabled = next[edit].Disabled
				next[edit] = entry
				authorize(next, edit, list[edit].Address)
			})
		})
	})
	for i, entry := range list {
		ui.Column().Style(widgets.Card).Children(func() {
			title := a.sourceInfo[entry.Address]
			toggle := "停用"
			if title == "" {
				title = "待检测"
			}
			if !entry.Trusted() {
				title = "待确认风险"
				if entry.Disabled {
					title = "已停用"
				}
				toggle = "启用"
			}
			if entry.Name != "" && !strings.HasPrefix(title, entry.Name) {
				title = entry.Name + " · " + title
			}
			ui.Text(title).Style(widgets.Strong)
			ui.Text(entry.Address).Style(widgets.Muted)
			widgets.Row(func() {
				a.button(toggle, func() {
					next := slices.Clone(list)
					next[i].Disabled = entry.Trusted()
					next[i].Consent = ""
					if next[i].Disabled {
						save(next)
						return
					}
					authorize(next, i, "")
				})
				a.button("编辑", func() { edit = i; input.Set(entry.Address); alias.Set(entry.Name) })
				a.button("删除", func() { save(slices.Delete(slices.Clone(list), i, i+1)) })
				if i > 0 {
					a.button("上移", func() { next := slices.Clone(list); next[i], next[i-1] = next[i-1], next[i]; save(next) })
				}
				a.button("测试", func() {
					a.run("测试数据源", func(ctx context.Context, n *network) (func(), string, error) {
						if !entry.Trusted() && !a.trustSource("", entry.Address) {
							return nil, "已取消", nil
						}
						src, e := n.source(ctx, entry.Address)
						return nil, src.summary(), e
					})
				})
			})
		})
	}
}
