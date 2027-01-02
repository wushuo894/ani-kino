package player

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// 恢复失败时需要保留备份位置，避免被通用的占用提示遮盖。
var errAssetRestore = errors.New("恢复原组件失败")

// isWindowsAssetBusy 识别 Windows 重命名时的拒绝访问、共享冲突与文件锁冲突。
// 仅在 Windows 分支中判断，其他系统相同的错误码含义不同。
func isWindowsAssetBusy(err error) bool {
	const (
		accessDenied     syscall.Errno = 5
		sharingViolation syscall.Errno = 32
		lockViolation    syscall.Errno = 33
	)
	return errors.Is(err, accessDenied) || errors.Is(err, sharingViolation) || errors.Is(err, lockViolation)
}

// retryWindowsAssetRename 短暂等待自检进程退出后仍被占用的文件，取消时立即结束等待。
func retryWindowsAssetRename(ctx context.Context, rename func() error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := rename()
		if !isWindowsAssetBusy(err) || attempt == 7 {
			return err
		}
		// 由 50ms 逐步增加到 500ms，累计最多等待 2.25 秒。
		delay := min(50*time.Millisecond<<attempt, 500*time.Millisecond)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// renameAssetDirectory 备份、安装和恢复目录共用重试规则，其他平台仍只改名一次。
func renameAssetDirectory(ctx context.Context, from, to string) error {
	if runtime.GOOS == "windows" {
		return retryWindowsAssetRename(ctx, func() error { return os.Rename(from, to) })
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(from, to)
}

// publishAssetDirectory 只在 Windows 无法移动已准备好的目录时，改用新副本安装。
func publishAssetDirectory(ctx context.Context, stageDir, targetDir string) error {
	err := renameAssetDirectory(ctx, stageDir, targetDir)
	if runtime.GOOS != "windows" || !isWindowsAssetBusy(err) {
		return err
	}
	// 目标目录已存在或不可访问时不能继续，避免意外覆盖其他进程刚安装的组件。
	if _, statErr := os.Lstat(targetDir); !errors.Is(statErr, os.ErrNotExist) {
		return err
	}
	return publishAssetCopy(ctx, stageDir, targetDir)
}

// publishAssetCopy 将自检过的内容复制到同级临时目录，全部写入成功后再整体改名。
func publishAssetCopy(ctx context.Context, stageDir, targetDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	copyDir, copyErr := os.MkdirTemp(filepath.Dir(targetDir), ".asset-copy-")
	if copyErr != nil {
		return copyErr
	}
	defer os.RemoveAll(copyDir)
	if err := os.CopyFS(copyDir, os.DirFS(stageDir)); err != nil {
		return fmt.Errorf("复制运行组件失败：%w", err)
	}
	if err := renameAssetDirectory(ctx, copyDir, targetDir); err != nil {
		return err
	}
	// 副本已就位，原临时目录可能仍在被占用，清理失败不影响已安装的组件。
	if err := os.RemoveAll(stageDir); err != nil {
		log.Printf("[AniKino][Player] 清理组件临时目录失败：%v", err)
	}
	return nil
}

// swapDirectoryAtomic 备份旧组件后整体切换目录，保留安装后自检所需的回滚与清理操作。
func swapDirectoryAtomic(ctx context.Context, stageDir, targetDir string) (rollback func() error, cleanupBackup func(), err error) {
	backupDir := ""
	if _, statErr := os.Lstat(targetDir); statErr == nil {
		backupDir = fmt.Sprintf("%s.bak.%d", targetDir, time.Now().UnixNano())
		if err := renameAssetDirectory(ctx, targetDir, backupDir); err != nil {
			return nil, nil, err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, nil, statErr
	}
	// 用户取消下载时也必须恢复已移走的旧目录，不能沿用已取消的上下文。
	restore := func() error {
		if backupDir == "" {
			return nil
		}
		return renameAssetDirectory(context.WithoutCancel(ctx), backupDir, targetDir)
	}
	if err := publishAssetDirectory(ctx, stageDir, targetDir); err != nil {
		if restoreErr := restore(); restoreErr != nil {
			return nil, nil, errors.Join(err, fmt.Errorf("%w，备份保留在 %s：%w", errAssetRestore, backupDir, restoreErr))
		}
		return nil, nil, err
	}
	rollback = func() error {
		if err := os.RemoveAll(targetDir); err != nil {
			return err
		}
		return restore()
	}
	cleanupBackup = func() {
		if backupDir != "" {
			_ = os.RemoveAll(backupDir)
		}
	}
	return rollback, cleanupBackup, nil
}
