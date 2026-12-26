//go:build linux

package macisland

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	mprisObjectPath    = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	mprisRootInterface = "org.mpris.MediaPlayer2"
	mprisPlayInterface = "org.mpris.MediaPlayer2.Player"
)

type mprisController struct {
	mu           sync.Mutex
	inited       bool
	conn         *dbus.Conn
	props        *prop.Properties
	handlers     RemoteHandlers
	artKey       string
	artFilePath  string
	artFileURL   string
	lastTrackID  dbus.ObjectPath
	lastPosUs    int64
}

var mpris = &mprisController{}

type mprisRoot struct {
	ctrl *mprisController
}

func (r *mprisRoot) Raise() *dbus.Error {
	r.ctrl.mu.Lock()
	cb := r.ctrl.handlers.OnRaise
	r.ctrl.mu.Unlock()
	if cb != nil {
		go cb()
	}
	return nil
}

func (r *mprisRoot) Quit() *dbus.Error {
	return nil
}

type mprisPlayer struct {
	ctrl *mprisController
}

func (p *mprisPlayer) Play() *dbus.Error {
	p.ctrl.mu.Lock()
	cb := p.ctrl.handlers.OnPlay
	p.ctrl.mu.Unlock()
	if cb != nil {
		go cb()
	}
	return nil
}

func (p *mprisPlayer) Pause() *dbus.Error {
	p.ctrl.mu.Lock()
	cb := p.ctrl.handlers.OnPause
	p.ctrl.mu.Unlock()
	if cb != nil {
		go cb()
	}
	return nil
}

func (p *mprisPlayer) PlayPause() *dbus.Error {
	p.ctrl.mu.Lock()
	cb := p.ctrl.handlers.OnTogglePause
	p.ctrl.mu.Unlock()
	if cb != nil {
		go cb()
	}
	return nil
}

func (p *mprisPlayer) Stop() *dbus.Error {
	p.ctrl.mu.Lock()
	cb := p.ctrl.handlers.OnStop
	p.ctrl.mu.Unlock()
	if cb != nil {
		go cb()
	}
	return nil
}

func (p *mprisPlayer) Next() *dbus.Error {
	p.ctrl.mu.Lock()
	cb := p.ctrl.handlers.OnNext
	p.ctrl.mu.Unlock()
	if cb != nil {
		go cb()
	}
	return nil
}

func (p *mprisPlayer) Previous() *dbus.Error {
	p.ctrl.mu.Lock()
	cb := p.ctrl.handlers.OnPrevious
	p.ctrl.mu.Unlock()
	if cb != nil {
		go cb()
	}
	return nil
}

func (p *mprisPlayer) SeekOffset(offsetUs int64) *dbus.Error {
	sec := float64(offsetUs) / 1e6
	p.ctrl.mu.Lock()
	fwd := p.ctrl.handlers.OnSkipForward
	back := p.ctrl.handlers.OnSkipBackward
	p.ctrl.mu.Unlock()
	if sec >= 0 && fwd != nil {
		go fwd(sec)
	} else if sec < 0 && back != nil {
		go back(-sec)
	}
	return nil
}

func (p *mprisPlayer) SetPosition(_ dbus.ObjectPath, positionUs int64) *dbus.Error {
	if positionUs < 0 {
		positionUs = 0
	}
	sec := float64(positionUs) / 1e6
	p.ctrl.mu.Lock()
	cb := p.ctrl.handlers.OnSeek
	p.ctrl.mu.Unlock()
	if cb != nil {
		go cb(sec)
	}
	return nil
}

func (p *mprisPlayer) OpenUri(_ string) *dbus.Error {
	return nil
}

func (c *mprisController) ensureInitLocked() bool {
	if c.inited {
		return c.conn != nil && c.props != nil
	}
	c.inited = true

	conn, err := dbus.SessionBus()
	if err != nil {
		log.Printf("[AniKino][Linux] 连接会话 D-Bus 失败（已忽略 MPRIS2）：%v", err)
		return false
	}

	busName := "org.mpris.MediaPlayer2.anikino"
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		busName = fmt.Sprintf("org.mpris.MediaPlayer2.anikino.instance%d", os.Getpid())
		if _, err2 := conn.RequestName(busName, dbus.NameFlagDoNotQueue); err2 != nil {
			log.Printf("[AniKino][Linux] 注册 MPRIS2 总线名失败：%v", err2)
			return false
		}
	}

	rootObj := &mprisRoot{ctrl: c}
	playObj := &mprisPlayer{ctrl: c}
	if err := conn.Export(rootObj, mprisObjectPath, mprisRootInterface); err != nil {
		log.Printf("[AniKino][Linux] 导出 MPRIS2 Root 接口失败：%v", err)
		return false
	}
	playMethodMap := map[string]string{
		"SeekOffset": "Seek",
	}
	if err := conn.ExportWithMap(playObj, playMethodMap, mprisObjectPath, mprisPlayInterface); err != nil {
		log.Printf("[AniKino][Linux] 导出 MPRIS2 Player 接口失败：%v", err)
		return false
	}

	propsSpec := map[string]map[string]*prop.Prop{
		mprisRootInterface: {
			"CanQuit":             {Value: false, Writable: false, Emit: prop.EmitTrue},
			"CanRaise":            {Value: true, Writable: false, Emit: prop.EmitTrue},
			"HasTrackList":        {Value: false, Writable: false, Emit: prop.EmitTrue},
			"Identity":            {Value: "AniKino", Writable: false, Emit: prop.EmitTrue},
			"DesktopEntry":        {Value: "anikino", Writable: false, Emit: prop.EmitTrue},
			"SupportedUriSchemes": {Value: []string{"file", "http", "https"}, Writable: false, Emit: prop.EmitTrue},
			"SupportedMimeTypes":  {Value: []string{"video/x-matroska", "video/mp4", "video/webm", "video/quicktime"}, Writable: false, Emit: prop.EmitTrue},
		},
		mprisPlayInterface: {
			"PlaybackStatus": {Value: "Stopped", Writable: false, Emit: prop.EmitTrue},
			"Rate":           {Value: 1.0, Writable: false, Emit: prop.EmitTrue},
			"Metadata":       {Value: map[string]dbus.Variant{}, Writable: false, Emit: prop.EmitTrue},
			"Volume":         {Value: 1.0, Writable: false, Emit: prop.EmitTrue},
			"Position":       {Value: int64(0), Writable: false, Emit: prop.EmitFalse},
			"MinimumRate":    {Value: 0.25, Writable: false, Emit: prop.EmitTrue},
			"MaximumRate":    {Value: 4.0, Writable: false, Emit: prop.EmitTrue},
			"CanGoNext":      {Value: false, Writable: false, Emit: prop.EmitTrue},
			"CanGoPrevious":  {Value: false, Writable: false, Emit: prop.EmitTrue},
			"CanPlay":        {Value: false, Writable: false, Emit: prop.EmitTrue},
			"CanPause":       {Value: false, Writable: false, Emit: prop.EmitTrue},
			"CanSeek":        {Value: false, Writable: false, Emit: prop.EmitTrue},
			"CanControl":     {Value: true, Writable: false, Emit: prop.EmitTrue},
		},
	}

	p, err := prop.Export(conn, mprisObjectPath, propsSpec)
	if err != nil {
		log.Printf("[AniKino][Linux] 导出 MPRIS2 属性失败：%v", err)
		return false
	}

	playMethods := introspect.Methods(playObj)
	for i := range playMethods {
		if playMethods[i].Name == "SeekOffset" {
			playMethods[i].Name = "Seek"
		}
	}
	node := &introspect.Node{
		Name: string(mprisObjectPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:       mprisRootInterface,
				Methods:    introspect.Methods(rootObj),
				Properties: p.Introspection(mprisRootInterface),
			},
			{
				Name:       mprisPlayInterface,
				Methods:    playMethods,
				Properties: p.Introspection(mprisPlayInterface),
				Signals: []introspect.Signal{
					{
						Name: "Seeked",
						Args: []introspect.Arg{{Name: "Position", Type: "x"}},
					},
				},
			},
		},
	}
	_ = conn.Export(introspect.NewIntrospectable(node), mprisObjectPath, "org.freedesktop.DBus.Introspectable")

	c.conn = conn
	c.props = p
	return true
}

func (c *mprisController) writeArtworkLocked(key string, raw []byte) string {
	if key == "" || len(raw) == 0 {
		return c.artFileURL
	}
	if key == c.artKey && c.artFileURL != "" {
		return c.artFileURL
	}
	path := filepath.Join(os.TempDir(), fmt.Sprintf("anikino-mpris-art-%d.img", os.Getpid()))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return c.artFileURL
	}
	c.artKey = key
	c.artFilePath = path
	c.artFileURL = (&url.URL{Scheme: "file", Path: path}).String()
	return c.artFileURL
}

func (c *mprisController) cleanupArtworkLocked() {
	if c.artFilePath != "" {
		_ = os.Remove(c.artFilePath)
		c.artFilePath = ""
	}
	c.artKey = ""
	c.artFileURL = ""
}

func makeTrackObjectPath(title, artist string) dbus.ObjectPath {
	sum := sha1.Sum([]byte(title + "|" + artist))
	return dbus.ObjectPath("/io/github/wushuo894/anikino/track/" + hex.EncodeToString(sum[:8]))
}

// SetWindowHandle 在 Linux 上无需绑定窗口句柄。
func SetWindowHandle(_ uintptr) {}

// InitNowPlaying 初始化 Linux MPRIS2 D-Bus 服务。
func InitNowPlaying(handlers RemoteHandlers) {
	mpris.mu.Lock()
	mpris.handlers = handlers
	mpris.ensureInitLocked()
	mpris.mu.Unlock()
}

// UpdateNowPlaying 向 Linux 桌面环境（GNOME / KDE / playerctl）同步当前播放信息与进度。
func UpdateNowPlaying(info NowPlayingInfo) {
	mpris.mu.Lock()
	defer mpris.mu.Unlock()
	if !mpris.ensureInitLocked() {
		return
	}

	status := "Paused"
	if info.Playing {
		status = "Playing"
	}
	rate := info.PlaybackRate
	if rate <= 0 {
		rate = 1.0
	}

	trackID := makeTrackObjectPath(info.Title, info.Artist)
	meta := map[string]dbus.Variant{
		"mpris:trackid": dbus.MakeVariant(trackID),
	}
	if info.DurationSec > 0 {
		meta["mpris:length"] = dbus.MakeVariant(int64(info.DurationSec * 1e6))
	}
	if info.Title != "" {
		meta["xesam:title"] = dbus.MakeVariant(info.Title)
	}
	if info.Artist != "" {
		meta["xesam:artist"] = dbus.MakeVariant([]string{info.Artist})
	}
	if info.Album != "" {
		meta["xesam:album"] = dbus.MakeVariant(info.Album)
	}
	if artURL := mpris.writeArtworkLocked(info.ArtworkKey, info.ArtworkBytes); artURL != "" {
		meta["mpris:artUrl"] = dbus.MakeVariant(artURL)
	}

	posUs := int64(math.Max(0, info.ElapsedSec) * 1e6)
	jumped := mpris.lastTrackID == trackID && math.Abs(float64(posUs-mpris.lastPosUs)) > 3.5e6
	mpris.lastTrackID = trackID
	mpris.lastPosUs = posUs

	mpris.props.SetMust(mprisPlayInterface, "PlaybackStatus", status)
	mpris.props.SetMust(mprisPlayInterface, "Rate", rate)
	mpris.props.SetMust(mprisPlayInterface, "Metadata", meta)
	mpris.props.SetMust(mprisPlayInterface, "Position", posUs)
	mpris.props.SetMust(mprisPlayInterface, "CanGoNext", info.CanNext)
	mpris.props.SetMust(mprisPlayInterface, "CanGoPrevious", info.CanPrevious)
	mpris.props.SetMust(mprisPlayInterface, "CanPlay", true)
	mpris.props.SetMust(mprisPlayInterface, "CanPause", true)
	mpris.props.SetMust(mprisPlayInterface, "CanSeek", info.DurationSec > 0)

	if jumped && mpris.conn != nil {
		_ = mpris.conn.Emit(mprisObjectPath, mprisPlayInterface+".Seeked", posUs)
	}
}

// ClearNowPlaying 停止播放时重置 MPRIS2 状态并清理临时封面文件。
func ClearNowPlaying() {
	mpris.mu.Lock()
	defer mpris.mu.Unlock()
	mpris.cleanupArtworkLocked()
	mpris.lastTrackID = ""
	mpris.lastPosUs = 0
	if mpris.props == nil {
		return
	}
	mpris.props.SetMust(mprisPlayInterface, "PlaybackStatus", "Stopped")
	mpris.props.SetMust(mprisPlayInterface, "Metadata", map[string]dbus.Variant{})
	mpris.props.SetMust(mprisPlayInterface, "Position", int64(0))
	mpris.props.SetMust(mprisPlayInterface, "CanGoNext", false)
	mpris.props.SetMust(mprisPlayInterface, "CanGoPrevious", false)
	mpris.props.SetMust(mprisPlayInterface, "CanPlay", false)
	mpris.props.SetMust(mprisPlayInterface, "CanPause", false)
	mpris.props.SetMust(mprisPlayInterface, "CanSeek", false)
}
