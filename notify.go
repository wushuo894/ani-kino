package main

import (
	"fmt"
	"log"
	"strings"

	"github.com/egoist/mygo"

	"github.com/wushuo894/ani-kino/internal/model"
)

// sendSystemNotification 使用 mygo 原生三端通知推送后台任务结果。
// 仅在用户开启系统通知、当前运行环境支持且主窗口不在前台时发送，避免打扰前台操作。
func (a *App) sendSystemNotification(id, group, title, subtitle, body string) {
	if a.store == nil || !mygo.NotificationsSupported() {
		return
	}
	cfg, err := a.store.GetSettings()
	if err != nil || !cfg.EnableSystemNotify {
		return
	}

	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	// 主窗口可见且正处于前台焦点时，应用内已有实时提示，不再重复弹系统通知
	if w != nil && !w.IsDestroyed() && w.IsVisible() && !w.IsMinimized() && w.IsFocused() {
		return
	}

	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:       strings.TrimSpace(id),
		Group:    strings.TrimSpace(group),
		Title:    strings.TrimSpace(title),
		Subtitle: strings.TrimSpace(subtitle),
		Body:     strings.TrimSpace(body),
	})
	n.OnClick(func() {
		a.bringMainWindowToFront()
	})
	go func() {
		if err := n.Show(); err != nil {
			log.Printf("[Notify] 发送系统通知失败（%s）：%v", title, err)
		}
	}()
}

// bringMainWindowToFront 点击系统通知时恢复并聚焦主窗口。
func (a *App) bringMainWindowToFront() {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w == nil || w.IsDestroyed() {
		return
	}
	if w.IsMinimized() {
		w.Restore()
	}
	w.Show()
	w.Focus()
}

// notifyScanCompleted 在媒体库扫描/刮削进入终态（done / error）时触发后台系统通知。
func (a *App) notifyScanCompleted(prog model.ScanProgress) {
	name := strings.TrimSpace(prog.SourceName)
	if name == "" {
		name = "媒体库"
	}
	id := "scan-" + prog.SourceID
	switch prog.Stage {
	case "done":
		body := strings.TrimSpace(prog.Message)
		if body == "" {
			body = fmt.Sprintf("共入库 %d 部作品 / %d 集", prog.Items, prog.Episodes)
		}
		a.sendSystemNotification(id, "scan", fmt.Sprintf("「%s」扫描完成", name), "", body)
	case "error":
		body := strings.TrimSpace(prog.LastError)
		if body == "" {
			body = strings.TrimSpace(prog.Message)
		}
		if body == "" {
			body = "扫描或刮削过程中出现异常，请打开应用查看详情"
		}
		a.sendSystemNotification(id, "scan", fmt.Sprintf("「%s」扫描失败", name), "", body)
	}
}
