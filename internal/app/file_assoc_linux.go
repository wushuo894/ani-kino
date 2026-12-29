//go:build linux

package app

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

const linuxDesktopEntry = "anikino.desktop"

var linuxExtMIMEMap = map[string]string{
	"mkv":   "video/x-matroska",
	"mk3d":  "video/x-matroska",
	"mp4":   "video/mp4",
	"m4v":   "video/x-m4v",
	"webm":  "video/webm",
	"mov":   "video/quicktime",
	"avi":   "video/x-msvideo",
	"ts":    "video/mp2t",
	"m2ts":  "video/mp2t",
	"flv":   "video/x-flv",
	"wmv":   "video/x-ms-wmv",
	"rmvb":  "application/vnd.rn-realmedia-vbr",
	"mpg":   "video/mpeg",
	"mpeg":  "video/mpeg",
	"ogv":   "video/ogg",
	"iso":   "application/x-cd-image",
	"strm":  "application/x-anikino-strm",
	"akpkg": "application/x-anikino-plugin",
}

func isLinuxExtensionDefault(xdgMime, ext string) bool {
	mime, ok := linuxExtMIMEMap[ext]
	if !ok {
		return false
	}
	out, err := exec.Command(xdgMime, "query", "default", mime).Output()
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(string(out)), linuxDesktopEntry)
}

func getPlatformFileAssociationStatus() model.FileAssociationStatus {
	groups := defaultFileAssociationGroups()
	st := model.FileAssociationStatus{
		Platform:  runtime.GOOS,
		Supported: true,
		Groups:    groups,
	}
	xdgMime, err := exec.LookPath("xdg-mime")
	if err != nil {
		st.Available = false
		st.UnavailableHint = "未检测到 xdg-mime 工具，请在桌面环境的文件属性中手动设置默认应用"
		return st
	}
	st.Available = true
	for i := range st.Groups {
		matched := 0
		for _, ext := range st.Groups[i].Extensions {
			if isLinuxExtensionDefault(xdgMime, ext) {
				matched++
			}
		}
		st.Groups[i].MatchedCount = matched
	}
	return st
}

func applyPlatformFileAssociations(exts []string) (model.FileAssociationApplyResult, error) {
	xdgMime, err := exec.LookPath("xdg-mime")
	if err != nil {
		return model.FileAssociationApplyResult{}, errors.New("未检测到 xdg-mime 工具")
	}
	var res model.FileAssociationApplyResult
	for _, ext := range exts {
		mime, ok := linuxExtMIMEMap[ext]
		if !ok {
			res.Failed++
			res.FailedExt = append(res.FailedExt, ext)
			continue
		}
		if err := exec.Command(xdgMime, "default", linuxDesktopEntry, mime).Run(); err != nil {
			res.Failed++
			res.FailedExt = append(res.FailedExt, ext)
		} else {
			res.Succeeded++
		}
	}
	if res.Succeeded == 0 && res.Failed > 0 {
		return res, errors.New("设置默认打开方式失败，请确认桌面快捷方式已安装")
	}
	return res, nil
}

func openPlatformDefaultAppsSettings() (model.FileAssociationApplyResult, error) {
	return model.FileAssociationApplyResult{}, nil
}
