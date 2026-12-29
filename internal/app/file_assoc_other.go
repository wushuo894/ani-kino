//go:build !darwin && !windows && !linux

package app

import (
	"errors"
	"runtime"

	"github.com/wushuo894/ani-kino/internal/model"
)

func getPlatformFileAssociationStatus() model.FileAssociationStatus {
	return model.FileAssociationStatus{
		Platform:        runtime.GOOS,
		Supported:       false,
		Available:       false,
		UnavailableHint: "当前系统暂不支持一键设置文件默认打开方式",
		Groups:          defaultFileAssociationGroups(),
	}
}

func applyPlatformFileAssociations(_ []string) (model.FileAssociationApplyResult, error) {
	return model.FileAssociationApplyResult{}, errors.New("当前系统暂不支持一键设置文件默认打开方式")
}

func openPlatformDefaultAppsSettings() (model.FileAssociationApplyResult, error) {
	return model.FileAssociationApplyResult{}, errors.New("当前系统暂不支持打开默认应用设置")
}
