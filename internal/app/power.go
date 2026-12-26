package app

import (
	"log"

	"github.com/egoist/mygo"
)

// initPowerManagement 注册系统锁屏与休眠监听，锁屏或进入睡眠时自动暂停正在播放的视频。
func (a *App) initPowerManagement() {
	pauseIfPlaying := func(reason string) {
		if a.player == nil {
			return
		}
		st := a.player.GetPlaybackState()
		if !st.Active || st.Paused {
			return
		}
		if err := a.player.SetProperty("pause", "yes"); err != nil {
			log.Printf("[Power] %s 自动暂停播放失败：%v", reason, err)
			return
		}
		a.syncPlaybackKeepAwake(false)
		a.syncNowPlayingState(true)
		log.Printf("[Power] 检测到系统%s，已自动暂停播放", reason)
	}

	offLock := mygo.Power.OnLockScreen(func() {
		pauseIfPlaying("锁屏")
	})
	offSuspend := mygo.Power.OnSuspend(func() {
		pauseIfPlaying("休眠")
	})

	a.powerMu.Lock()
	a.powerOffs = append(a.powerOffs, offLock, offSuspend)
	a.powerMu.Unlock()
}

// syncPlaybackKeepAwake 根据播放器是否正在播放动态持有/释放防息屏锁（暂停或停止后立即释放）。
func (a *App) syncPlaybackKeepAwake(playing bool) {
	a.powerMu.Lock()
	defer a.powerMu.Unlock()

	if playing {
		if a.releasePlayAwake == nil {
			a.releasePlayAwake = mygo.Power.KeepAwake("AniKino video playback", true)
		}
		return
	}
	if a.releasePlayAwake != nil {
		a.releasePlayAwake()
		a.releasePlayAwake = nil
	}
}

// syncScanKeepRunning 根据当前是否存在运行中的扫描/刮削任务动态持有/释放防系统休眠锁。
func (a *App) syncScanKeepRunning() {
	active, _ := a.hasActiveScans()

	a.powerMu.Lock()
	defer a.powerMu.Unlock()

	if active {
		if a.releaseScanAwake == nil {
			a.releaseScanAwake = mygo.Power.KeepRunning("AniKino library scan")
		}
		return
	}
	if a.releaseScanAwake != nil {
		a.releaseScanAwake()
		a.releaseScanAwake = nil
	}
}

// syncDownloadKeepRunning 根据当前是否有进行中的下载任务及用户开关，动态持有/释放防系统休眠锁。
func (a *App) syncDownloadKeepRunning(active bool) {
	shouldKeep := false
	if active && a.store != nil {
		if cfg, err := a.store.GetSettings(); err == nil && cfg.DownloadPreventSleep {
			shouldKeep = true
		}
	}

	a.powerMu.Lock()
	defer a.powerMu.Unlock()

	if shouldKeep {
		if a.releaseDownloadAwake == nil {
			a.releaseDownloadAwake = mygo.Power.KeepRunning("AniKino media download")
		}
		return
	}
	if a.releaseDownloadAwake != nil {
		a.releaseDownloadAwake()
		a.releaseDownloadAwake = nil
	}
}

// shutdownPowerManagement 退出应用时释放所有防息屏/防休眠断言与电源事件监听。
func (a *App) shutdownPowerManagement() {
	a.powerMu.Lock()
	playRel := a.releasePlayAwake
	a.releasePlayAwake = nil
	scanRel := a.releaseScanAwake
	a.releaseScanAwake = nil
	dlRel := a.releaseDownloadAwake
	a.releaseDownloadAwake = nil
	offs := a.powerOffs
	a.powerOffs = nil
	a.powerMu.Unlock()

	if playRel != nil {
		playRel()
	}
	if scanRel != nil {
		scanRel()
	}
	if dlRel != nil {
		dlRel()
	}
	for _, off := range offs {
		if off != nil {
			off()
		}
	}
}
