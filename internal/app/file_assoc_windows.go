//go:build windows

package app

import (
	"fmt"
	"os/exec"
	"runtime"

	"github.com/wushuo894/ani-kino/internal/model"
)

func getPlatformFileAssociationStatus() model.FileAssociationStatus {
	return model.FileAssociationStatus{
		Platform:        runtime.GOOS,
		Supported:       false,
		OpenSettingsURL: true,
		Available:       true,
		Groups:          defaultFileAssociationGroups(),
	}
}

func applyPlatformFileAssociations(_ []string) (model.FileAssociationApplyResult, error) {
	return openPlatformDefaultAppsSettings()
}

func openPlatformDefaultAppsSettings() (model.FileAssociationApplyResult, error) {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", "ms-settings:defaultapps")
	if err := cmd.Start(); err != nil {
		return model.FileAssociationApplyResult{}, fmt.Errorf("打开 Windows 默认应用设置页失败：%w", err)
	}
	return model.FileAssociationApplyResult{}, nil
}
