//go:build darwin

package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	cfStringEncodingUTF8 uint32 = 0x08000100
	cfURLPOSIXPathStyle  int64  = 0
	lsUnknownType        uint32 = 0
	lsUnknownCreator     uint32 = 0
	lsRolesViewer        uint32 = 0x00000002
	lsRolesAll           uint32 = 0xFFFFFFFF
)

var (
	fileAssocOnce sync.Once
	fileAssocErr  error

	cfStringCreateWithCString func(alloc uintptr, cStr *byte, encoding uint32) uintptr
	cfStringGetCString        func(theString uintptr, buffer *byte, bufferSize int64, encoding uint32) bool
	cfURLCopyFileSystemPath   func(anURL uintptr, pathStyle int64) uintptr
	cfRelease                 func(cf uintptr)

	utTypeCreatePreferredIdentifierForTag  func(inTagClass, inTag, inConformingToUTI uintptr) uintptr
	lsCopyDefaultRoleHandlerForContentType func(inContentType uintptr, inRole uint32) uintptr
	lsSetDefaultRoleHandlerForContentType  func(inContentType uintptr, inRole uint32, inHandlerBundleID uintptr) int32
	lsGetApplicationForInfo                func(inType, inCreator uint32, inExtension uintptr, inRoleMask uint32, outAppRef uintptr, outAppURL *uintptr) int32
	utTagClassFilenameExtension            uintptr
)

func initDarwinFileAssoc() error {
	fileAssocOnce.Do(func() {
		cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			fileAssocErr = fmt.Errorf("加载 CoreFoundation 失败：%w", err)
			return
		}
		csLib, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			fileAssocErr = fmt.Errorf("加载 CoreServices 失败：%w", err)
			return
		}
		purego.RegisterLibFunc(&cfStringCreateWithCString, cfLib, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&cfStringGetCString, cfLib, "CFStringGetCString")
		purego.RegisterLibFunc(&cfURLCopyFileSystemPath, cfLib, "CFURLCopyFileSystemPath")
		purego.RegisterLibFunc(&cfRelease, cfLib, "CFRelease")

		purego.RegisterLibFunc(&utTypeCreatePreferredIdentifierForTag, csLib, "UTTypeCreatePreferredIdentifierForTag")
		purego.RegisterLibFunc(&lsCopyDefaultRoleHandlerForContentType, csLib, "LSCopyDefaultRoleHandlerForContentType")
		purego.RegisterLibFunc(&lsSetDefaultRoleHandlerForContentType, csLib, "LSSetDefaultRoleHandlerForContentType")
		purego.RegisterLibFunc(&lsGetApplicationForInfo, csLib, "LSGetApplicationForInfo")

		// kUTTagClassFilenameExtension 在 Apple CoreServices 中的标准常量值为 "public.filename-extension"。
		utTagClassFilenameExtension = makeCFString("public.filename-extension")
		if utTagClassFilenameExtension == 0 {
			fileAssocErr = errors.New("初始化扩展名标签常量失败")
			return
		}
	})
	return fileAssocErr
}

func makeCFString(s string) uintptr {
	buf := append([]byte(s), 0)
	return cfStringCreateWithCString(0, &buf[0], cfStringEncodingUTF8)
}

func readCFString(cf uintptr) string {
	if cf == 0 {
		return ""
	}
	var buf [512]byte
	if !cfStringGetCString(cf, &buf[0], int64(len(buf)), cfStringEncodingUTF8) {
		return ""
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return ""
}

// currentDarwinBundleInfo 读取当前运行进程的 Bundle ID 与 .app 路径。
// 仅打包后的 .app 应用具备有效 Bundle ID；开发态 go run 时返回空字符串。
func currentDarwinBundleInfo() (bundleID, bundlePath string) {
	cls := objc.GetClass("NSBundle")
	if cls == 0 {
		return "", ""
	}
	mainBundle := objc.Send[objc.ID](objc.ID(cls), objc.RegisterName("mainBundle"))
	if mainBundle == 0 {
		return "", ""
	}
	nsID := objc.Send[objc.ID](mainBundle, objc.RegisterName("bundleIdentifier"))
	if nsID == 0 {
		return "", ""
	}
	nsPath := objc.Send[objc.ID](mainBundle, objc.RegisterName("bundlePath"))
	// NSString 与 CFStringRef 为 Apple 官方 toll-free bridged，可直接复用 CFStringGetCString 读取。
	return strings.TrimSpace(readCFString(uintptr(nsID))), strings.TrimSpace(readCFString(uintptr(nsPath)))
}

func darwinExtensionUTI(ext string) uintptr {
	cfExt := makeCFString(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), "."))
	if cfExt == 0 {
		return 0
	}
	defer cfRelease(cfExt)
	return utTypeCreatePreferredIdentifierForTag(utTagClassFilenameExtension, cfExt, 0)
}

// darwinDefaultAppPathForExtension 通过 LaunchServices 查询双击该扩展名时系统实际启动的 .app 路径。
// 相比 LSCopyDefaultRoleHandlerForContentType，可正确识别 dyn.* 动态 UTI（如自定义扩展名 .akpkg）。
func darwinDefaultAppPathForExtension(ext string) string {
	cfExt := makeCFString(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), "."))
	if cfExt == 0 {
		return ""
	}
	defer cfRelease(cfExt)
	var appURL uintptr
	if lsGetApplicationForInfo(lsUnknownType, lsUnknownCreator, cfExt, lsRolesAll, 0, &appURL) != 0 || appURL == 0 {
		return ""
	}
	defer cfRelease(appURL)
	cfPath := cfURLCopyFileSystemPath(appURL, cfURLPOSIXPathStyle)
	if cfPath == 0 {
		return ""
	}
	defer cfRelease(cfPath)
	return strings.TrimSpace(readCFString(cfPath))
}

func isDarwinExtensionDefault(ext, bundleID, bundlePath string) bool {
	if bundlePath != "" {
		if appPath := darwinDefaultAppPathForExtension(ext); appPath != "" {
			if strings.EqualFold(filepath.Clean(appPath), filepath.Clean(bundlePath)) {
				return true
			}
		}
	}
	uti := darwinExtensionUTI(ext)
	if uti == 0 {
		return false
	}
	defer cfRelease(uti)
	handler := lsCopyDefaultRoleHandlerForContentType(uti, lsRolesViewer)
	if handler == 0 {
		return false
	}
	defer cfRelease(handler)
	return strings.EqualFold(readCFString(handler), bundleID)
}

func getPlatformFileAssociationStatus() model.FileAssociationStatus {
	groups := defaultFileAssociationGroups()
	st := model.FileAssociationStatus{
		Platform:  runtime.GOOS,
		Supported: true,
		Groups:    groups,
	}
	if err := initDarwinFileAssoc(); err != nil {
		st.Available = false
		st.UnavailableHint = fmt.Sprintf("系统文件关联接口初始化失败：%v", err)
		return st
	}
	bundleID, bundlePath := currentDarwinBundleInfo()
	if bundleID == "" {
		st.Available = false
		st.UnavailableHint = "当前为开发运行模式，打包为 AniKino.app 后可一键设为系统默认打开方式"
		return st
	}
	st.Available = true
	for i := range st.Groups {
		matched := 0
		for _, ext := range st.Groups[i].Extensions {
			if isDarwinExtensionDefault(ext, bundleID, bundlePath) {
				matched++
			}
		}
		st.Groups[i].MatchedCount = matched
	}
	return st
}

func applyPlatformFileAssociations(exts []string) (model.FileAssociationApplyResult, error) {
	if err := initDarwinFileAssoc(); err != nil {
		return model.FileAssociationApplyResult{}, err
	}
	bundleID, bundlePath := currentDarwinBundleInfo()
	if bundleID == "" {
		return model.FileAssociationApplyResult{}, errors.New("当前为开发运行模式，打包为 AniKino.app 后才能设为默认打开方式")
	}
	cfBundleID := makeCFString(bundleID)
	if cfBundleID == 0 {
		return model.FileAssociationApplyResult{}, errors.New("构造应用标识失败")
	}
	defer cfRelease(cfBundleID)

	var res model.FileAssociationApplyResult
	for _, ext := range exts {
		uti := darwinExtensionUTI(ext)
		var code int32 = -1
		isDynamic := false
		if uti != 0 {
			isDynamic = strings.HasPrefix(readCFString(uti), "dyn.")
			if !isDynamic {
				code = lsSetDefaultRoleHandlerForContentType(uti, lsRolesAll, cfBundleID)
			}
			cfRelease(uti)
		}
		// macOS LaunchServices 禁止对 dyn.* 动态 UTI 写入覆盖表；若系统实际默认应用已是 AniKino（如专属 .akpkg）则视为生效。
		if code == 0 || isDarwinExtensionDefault(ext, bundleID, bundlePath) {
			res.Succeeded++
		} else {
			res.Failed++
			res.FailedExt = append(res.FailedExt, ext)
		}
	}
	if res.Succeeded == 0 && res.Failed > 0 {
		return res, errors.New("设置系统默认打开方式失败，请确认 AniKino.app 已安装至应用程序目录")
	}
	return res, nil
}

func openPlatformDefaultAppsSettings() (model.FileAssociationApplyResult, error) {
	return model.FileAssociationApplyResult{}, nil
}
