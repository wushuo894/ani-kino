package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/source/emby"
)

// ResolvedTarget 描述下载器开始或恢复下载前实时解析出的远端地址与上下文。
type ResolvedTarget struct {
	Source        model.MediaSource
	StreamURL     string
	Subtitles     []model.SubtitleTrack
	CanDownload   bool
	WithSubtitles bool
	// Recover 仅在传输故障时尝试备用线路，并验证对应媒体可读。
	Recover func(context.Context, error) (ResolvedTarget, bool)
}

// TaskStore 定义下载任务持久化接口（由 internal/store.Store 实现）。
type TaskStore interface {
	UpsertDownloadTask(task model.DownloadTask) error
	ListDownloadTasks() ([]model.DownloadTask, error)
	GetDownloadTask(id string) (*model.DownloadTask, error)
	DeleteDownloadTask(id string) error
	PauseActiveDownloadTasksOnStartup() error
}

// ResolverFunc 按任务实时解析最新流地址、外挂字幕与服务端下载权限。
type ResolverFunc func(ctx context.Context, task model.DownloadTask) (ResolvedTarget, error)

// ProgressCallback 在下载进度、速率或状态变化时通知上层广播事件。
type ProgressCallback func(ev model.DownloadSummaryEvent)

// CompleteCallback 在单个任务完成或失败时触发（可用于桌面系统通知）。
type CompleteCallback func(task model.DownloadTask)

type runningEntry struct {
	cancel context.CancelFunc
	reason string // "pause" | "cancel" | "shutdown"
}

// Manager 负责管理全部媒体下载任务的并发调度、断点续传、限速、独立 UA 与状态持久化。
type Manager struct {
	store      TaskStore
	resolver   ResolverFunc
	onProgress ProgressCallback
	onComplete CompleteCallback

	mu            sync.Mutex
	tasks         map[string]*model.DownloadTask
	order         []string // 按入队顺序记录排队任务 ID
	running       map[string]*runningEntry
	maxConcurrent  int
	speedLimitBps  int64 // 0 表示不限速
	rootDir        string
	maxRetries     int
	cleanEmptyDirs bool
	conflictPolicy string // overwrite | skip | rename
	closed         bool
	lastPersistError time.Time
}

// ManagerOptions 汇总下载器的运行期可调参数。
type ManagerOptions struct {
	MaxConcurrent  int
	SpeedLimitMB   int
	RootDir        string
	MaxRetries     int
	CleanEmptyDirs bool
	ConflictPolicy string
}

const (
	// resumeSafeBackoffBytes 断点续传时向前安全回退的字节数（64 KB），
	// 用于覆盖异常断电或强杀时文件末尾可能残留的未刷盘脏页。
	resumeSafeBackoffBytes int64 = 64 * 1024
	// progressPersistInterval 下载过程中定期将进度写入 SQLite 的节流间隔。
	progressPersistInterval = 3 * time.Second
)

// retryBackoffDelays 定义网络瞬断时的指数退避自动重试间隔（3s -> 10s -> 30s），可在测试中覆盖。
var retryBackoffDelays = []time.Duration{
	3 * time.Second,
	10 * time.Second,
	30 * time.Second,
}

// NewManager 初始化下载管理器，加载历史持久化任务并将上次未完成的任务自动置为已暂停，同时按本地 .part 文件真实大小校准进度。
func NewManager(st TaskStore, resolver ResolverFunc, onProgress ProgressCallback, onComplete CompleteCallback) *Manager {
	m := &Manager{
		store:         st,
		resolver:      resolver,
		onProgress:    onProgress,
		onComplete:    onComplete,
		tasks:          make(map[string]*model.DownloadTask),
		running:        make(map[string]*runningEntry),
		maxConcurrent:  2,
		maxRetries:     3,
		cleanEmptyDirs: true,
		conflictPolicy: "auto",
	}
	if st != nil {
		_ = st.PauseActiveDownloadTasksOnStartup()
		if list, err := st.ListDownloadTasks(); err == nil {
			for i := range list {
				t := list[i]
				if t.Status != model.DownloadStatusCompleted {
					tp := t.TempPath
					if tp == "" && t.SavePath != "" {
						tp = t.SavePath + ".anikino.part"
					}
					if tp != "" {
						var diskSize int64
						if info, statErr := os.Stat(tp); statErr == nil && !info.IsDir() {
							diskSize = info.Size()
						}
						if diskSize != t.DownloadedBytes {
							t.DownloadedBytes = diskSize
							_ = st.UpsertDownloadTask(t)
						}
					}
				}
				m.tasks[t.ID] = &t
			}
		}
	}
	return m
}

// Configure 动态更新最大并发下载数（1..5）与全局限速（MB/s，0 为不限速）。
func (m *Manager) Configure(maxConcurrent int, speedLimitMB int) {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	} else if maxConcurrent > 5 {
		maxConcurrent = 5
	}
	if speedLimitMB < 0 {
		speedLimitMB = 0
	}
	m.mu.Lock()
	m.maxConcurrent = maxConcurrent
	m.speedLimitBps = int64(speedLimitMB) * 1024 * 1024
	m.mu.Unlock()
	m.schedule()
}

// ConfigureOptions 一次性同步下载器并发数、限速、根目录、自动重试次数、空目录清理与同名冲突策略。
func (m *Manager) ConfigureOptions(opts ManagerOptions) {
	maxC := opts.MaxConcurrent
	if maxC < 1 {
		maxC = 1
	} else if maxC > 5 {
		maxC = 5
	}
	speedMB := opts.SpeedLimitMB
	if speedMB < 0 {
		speedMB = 0
	}
	retries := opts.MaxRetries
	if retries < 0 {
		retries = 0
	} else if retries > 5 {
		retries = 5
	}
	policy := strings.TrimSpace(strings.ToLower(opts.ConflictPolicy))
	if policy != "skip" && policy != "overwrite" {
		policy = "auto"
	}

	m.mu.Lock()
	m.maxConcurrent = maxC
	m.speedLimitBps = int64(speedMB) * 1024 * 1024
	m.rootDir = strings.TrimSpace(opts.RootDir)
	m.maxRetries = retries
	m.cleanEmptyDirs = opts.CleanEmptyDirs
	m.conflictPolicy = policy
	m.mu.Unlock()
	m.schedule()
}

// PauseActiveForPlayback 暂停当前进行中或排队中的任务并返回其 ID，供播放结束时精准恢复。
func (m *Manager) PauseActiveForPlayback() []string {
	m.mu.Lock()
	ids := make([]string, 0)
	for id, t := range m.tasks {
		if t.Status == model.DownloadStatusDownloading || t.Status == model.DownloadStatusQueued {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Pause(id)
	}
	return ids
}

// ResumeIDs 恢复指定任务 ID 列表中当前处于已暂停状态的任务。
func (m *Manager) ResumeIDs(ids []string) {
	for _, id := range ids {
		m.mu.Lock()
		t, ok := m.tasks[id]
		isPaused := ok && t.Status == model.DownloadStatusPaused
		m.mu.Unlock()
		if isPaused {
			_ = m.Resume(id)
		}
	}
}

// SetRootDir 更新程序设置的下载根目录，用于删除本地文件时限制向上清理空文件夹的边界。
func (m *Manager) SetRootDir(dir string) {
	m.mu.Lock()
	m.rootDir = strings.TrimSpace(dir)
	m.mu.Unlock()
}

// effectiveRootDir 返回规范化后的下载根目录（留空时回退至默认下载目录）。
func (m *Manager) effectiveRootDir() string {
	m.mu.Lock()
	root := m.rootDir
	m.mu.Unlock()
	if root == "" {
		return DefaultDownloadDir()
	}
	return root
}

// ActiveCount 返回当前正在下载或排队中的任务数量。
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	cnt := 0
	for _, t := range m.tasks {
		if t.Status == model.DownloadStatusDownloading || t.Status == model.DownloadStatusQueued {
			cnt++
		}
	}
	return cnt
}

// SeriesProgressCounts 返回指定剧集当前剩余未完成集数与总集数，用于判断整部剧是否已全部下载完成。
func (m *Manager) SeriesProgressCounts(sourceID, itemID string) (remaining int, total int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.MediaType == model.MediaMovie {
			continue
		}
		if t.SourceID == sourceID && t.ItemID == itemID {
			total++
			if t.Status != model.DownloadStatusCompleted {
				remaining++
			}
		}
	}
	return remaining, total
}

// FindCompletedFile 查找指定播放源/作品/分集对应的本地已下载视频路径；若未下载或文件已被移除则返回空字符串。
func (m *Manager) FindCompletedFile(sourceID, itemID, episodeID string) string {
	m.mu.Lock()
	var candidate string
	for _, t := range m.tasks {
		if t.Status == model.DownloadStatusCompleted &&
			t.SourceID == sourceID &&
			t.ItemID == itemID &&
			t.EpisodeID == episodeID &&
			t.SavePath != "" {
			candidate = t.SavePath
			break
		}
	}
	m.mu.Unlock()
	if candidate == "" {
		return ""
	}
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
		return candidate
	}
	return ""
}

// FindCompanionSubtitles 扫描与已下载视频文件同目录同前缀的本地外挂字幕列表，供离线优先播放直接加载。
func FindCompanionSubtitles(videoSavePath string) []model.SubtitleTrack {
	dir := filepath.Dir(videoSavePath)
	fileName := filepath.Base(videoSavePath)
	baseNoExt := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	if dir == "" || baseNoExt == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	prefix := baseNoExt + "."
	var out []model.SubtitleTrack
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == fileName || !strings.HasPrefix(name, prefix) {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !companionSubtitleExts[ext] {
			continue
		}
		lang := strings.TrimSuffix(strings.TrimPrefix(name, prefix), filepath.Ext(name))
		if lang == "" {
			lang = "外挂字幕"
		}
		fullPath := filepath.Join(dir, name)
		out = append(out, model.SubtitleTrack{
			Title:    "本地 · " + lang,
			Language: lang,
			Format:   strings.TrimPrefix(ext, "."),
			FilePath: fullPath,
			URL:      fullPath,
		})
	}
	return out
}

// List 返回全部任务快照（按创建时间倒序）。
func (m *Manager) List() []model.DownloadTask {
	m.mu.Lock()
	out := make([]model.DownloadTask, 0, len(m.tasks))
	for _, t := range m.tasks {
		cp := *t
		out = append(out, cp)
	}
	m.mu.Unlock()

	// 按创建时间倒序排列
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].CreatedAt > out[i].CreatedAt {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	// 轻量检测已完成任务的本地文件是否仍存在（锁外执行避免阻塞调度）
	for i := range out {
		if out[i].Status == model.DownloadStatusCompleted && out[i].SavePath != "" {
			if info, err := os.Stat(out[i].SavePath); err != nil || info.IsDir() {
				out[i].FileMissing = true
			}
		}
	}
	return out
}

// Enqueue 添加一个下载任务并触发调度；若同源同集已有未完成任务则直接唤醒或返回。
func (m *Manager) Enqueue(task model.DownloadTask) (model.DownloadTask, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return task, errors.New("下载管理器已关闭")
	}
	// 检查是否已有相同 source+item+episode 的进行中/排队/已完成任务
	for _, existing := range m.tasks {
		if existing.SourceID == task.SourceID && existing.ItemID == task.ItemID && existing.EpisodeID == task.EpisodeID {
			if existing.Status == model.DownloadStatusDownloading || existing.Status == model.DownloadStatusQueued {
				cp := *existing
				m.mu.Unlock()
				return cp, nil
			}
			if existing.Status == model.DownloadStatusCompleted {
				if _, err := os.Stat(existing.SavePath); err == nil {
					cp := *existing
					m.mu.Unlock()
					return cp, nil
				}
			}
			// 若处于 paused / failed / cancelled，复用任务 ID 重新入队
			task.ID = existing.ID
			task.CreatedAt = existing.CreatedAt
			break
		}
	}

	now := time.Now().UnixMilli()
	if task.CreatedAt == 0 {
		task.CreatedAt = now
	}
	task.UpdatedAt = now
	task.Status = model.DownloadStatusQueued
	task.ErrorMsg = ""
	task.SpeedBps = 0
	if task.TempPath == "" {
		task.TempPath = task.SavePath + ".anikino.part"
	}
	// 若已有临时续传文件，恢复其当前已下载字节数
	if st, err := os.Stat(task.TempPath); err == nil && !st.IsDir() {
		task.DownloadedBytes = st.Size()
	}

	cp := task
	m.tasks[task.ID] = &cp
	m.enqueueOrderLocked(task.ID)
	m.persistLocked(&cp)
	ev := m.buildSummaryLocked(&cp)
	m.mu.Unlock()

	m.emit(ev)
	m.schedule()
	// 调度器会更新 cp，返回未共享的入队快照。
	return task, nil
}

// Pause 暂停单个下载中或排队中的任务。
func (m *Manager) Pause(taskID string) error {
	m.mu.Lock()
	t, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return errors.New("未找到下载任务")
	}
	if entry, running := m.running[taskID]; running {
		entry.reason = "pause"
		entry.cancel()
		m.mu.Unlock()
		return nil
	}
	if t.Status == model.DownloadStatusQueued || t.Status == model.DownloadStatusDownloading {
		t.Status = model.DownloadStatusPaused
		t.SpeedBps = 0
		t.UpdatedAt = time.Now().UnixMilli()
		m.persistLocked(t)
		ev := m.buildSummaryLocked(t)
		m.mu.Unlock()
		m.emit(ev)
		return nil
	}
	m.mu.Unlock()
	return nil
}

// Resume 恢复已暂停或失败的下载任务（自动从 .part 断点续传）。
func (m *Manager) Resume(taskID string) error {
	m.mu.Lock()
	t, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return errors.New("未找到下载任务")
	}
	if t.Status == model.DownloadStatusDownloading || t.Status == model.DownloadStatusQueued || t.Status == model.DownloadStatusCompleted {
		m.mu.Unlock()
		return nil
	}
	t.Status = model.DownloadStatusQueued
	t.ErrorMsg = ""
	t.SpeedBps = 0
	t.UpdatedAt = time.Now().UnixMilli()
	m.enqueueOrderLocked(taskID)
	m.persistLocked(t)
	ev := m.buildSummaryLocked(t)
	m.mu.Unlock()

	m.emit(ev)
	m.schedule()
	return nil
}

// PauseAll 暂停全部下载中与排队中的任务。
func (m *Manager) PauseAll() {
	m.mu.Lock()
	ids := make([]string, 0)
	for id, t := range m.tasks {
		if t.Status == model.DownloadStatusDownloading || t.Status == model.DownloadStatusQueued {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Pause(id)
	}
}

// ResumeAll 恢复全部已暂停或失败的任务。
func (m *Manager) ResumeAll() {
	m.mu.Lock()
	ids := make([]string, 0)
	for id, t := range m.tasks {
		if t.Status == model.DownloadStatusPaused || t.Status == model.DownloadStatusFailed {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Resume(id)
	}
}

// Delete 删除下载任务记录，同时清理临时 .part 文件；deleteFile=true 时连同已完成的视频文件一并删除。
func (m *Manager) Delete(taskID string, deleteFile bool) error {
	m.mu.Lock()
	t, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	if entry, running := m.running[taskID]; running {
		entry.reason = "cancel"
		entry.cancel()
	}
	savePath := t.SavePath
	tempPath := t.TempPath
	delete(m.tasks, taskID)
	m.removeOrderLocked(taskID)
	if m.store != nil {
		_ = m.store.DeleteDownloadTask(taskID)
	}
	ev := m.buildSummaryLocked(nil)
	m.mu.Unlock()

	m.mu.Lock()
	cleanDirs := m.cleanEmptyDirs
	m.mu.Unlock()

	rootDir := m.effectiveRootDir()
	if tempPath != "" {
		if err := os.Remove(tempPath); err == nil && cleanDirs {
			cleanupEmptyParentDirs(filepath.Dir(tempPath), rootDir)
		}
	}
	if deleteFile && savePath != "" {
		if err := os.Remove(savePath); err == nil || os.IsNotExist(err) {
			removeCompanionSubtitles(savePath)
			if cleanDirs {
				cleanupEmptyParentDirs(filepath.Dir(savePath), rootDir)
			}
		}
	}
	m.emit(ev)
	m.schedule()
	return nil
}

var companionSubtitleExts = map[string]bool{
	".srt":    true,
	".ass":    true,
	".ssa":    true,
	".vtt":    true,
	".sub":    true,
	".idx":    true,
	".lrc":    true,
	".sup":    true,
	".subrip": true,
	".webvtt": true,
}

// removeCompanionSubtitles 删除与视频文件同目录、同文件名前缀的配套外挂字幕文件。
func removeCompanionSubtitles(videoSavePath string) {
	dir := filepath.Dir(videoSavePath)
	fileName := filepath.Base(videoSavePath)
	baseNoExt := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	if dir == "" || baseNoExt == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	prefix := baseNoExt + "."
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == fileName || !strings.HasPrefix(name, prefix) {
			continue
		}
		if companionSubtitleExts[strings.ToLower(filepath.Ext(name))] {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// cleanupEmptyParentDirs 从 dir 开始向上逐级删除空文件夹，最多清理到 rootDir 之下（绝不删除 rootDir 本身或越出 rootDir）。
func cleanupEmptyParentDirs(dir, rootDir string) {
	dir = strings.TrimSpace(dir)
	rootDir = strings.TrimSpace(rootDir)
	if dir == "" || rootDir == "" {
		return
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return
	}
	cur := filepath.Clean(absDir)
	root := filepath.Clean(absRoot)

	for {
		// 仅允许清理 root 的严格子目录，遇到 root 本身或超出 root 范围立即停止
		rel, err := filepath.Rel(root, cur)
		if err != nil || rel == "." || rel == "" || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			break
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			break
		}
		if len(entries) > 0 {
			// 若仅残留 macOS Finder 生成的 .DS_Store，视为逻辑空目录一并清理
			onlyDSStore := true
			for _, e := range entries {
				if e.IsDir() || e.Name() != ".DS_Store" {
					onlyDSStore = false
					break
				}
			}
			if !onlyDSStore {
				break
			}
			_ = os.Remove(filepath.Join(cur, ".DS_Store"))
		}
		if err := os.Remove(cur); err != nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
}

// ClearCompleted 批量清除所有已完成的下载记录（可选同步删除本地视频文件）。
func (m *Manager) ClearCompleted(deleteFiles bool) {
	m.mu.Lock()
	ids := make([]string, 0)
	for id, t := range m.tasks {
		if t.Status == model.DownloadStatusCompleted {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Delete(id, deleteFiles)
	}
}

// Shutdown 优雅停止全部运行中的下载任务并将其状态持久化为 paused。
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closed = true
	for _, entry := range m.running {
		entry.reason = "shutdown"
		entry.cancel()
	}
	for _, t := range m.tasks {
		if t.Status == model.DownloadStatusDownloading || t.Status == model.DownloadStatusQueued {
			t.Status = model.DownloadStatusPaused
			t.SpeedBps = 0
			m.persistLocked(t)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) enqueueOrderLocked(id string) {
	for _, existing := range m.order {
		if existing == id {
			return
		}
	}
	m.order = append(m.order, id)
}

func (m *Manager) removeOrderLocked(id string) {
	out := m.order[:0]
	for _, existing := range m.order {
		if existing != id {
			out = append(out, existing)
		}
	}
	m.order = out
}

// persistLocked 保存任务状态，持续写入失败时限频输出诊断日志。
func (m *Manager) persistLocked(t *model.DownloadTask) {
	if m.store != nil && t != nil {
		if err := m.store.UpsertDownloadTask(*t); err != nil && time.Since(m.lastPersistError) >= 5*time.Second {
			m.lastPersistError = time.Now()
			log.Printf("[AniKino][Download] persist_failed task=%q status=%s error=%s", t.ID, t.Status, netproxy.DiagnosticError(err))
		}
	}
}

func (m *Manager) buildSummaryLocked(changed *model.DownloadTask) model.DownloadSummaryEvent {
	var active int
	var totalSpeed int64
	for _, t := range m.tasks {
		if t.Status == model.DownloadStatusDownloading || t.Status == model.DownloadStatusQueued {
			active++
		}
		if t.Status == model.DownloadStatusDownloading {
			totalSpeed += t.SpeedBps
		}
	}
	ev := model.DownloadSummaryEvent{
		ActiveCount: active,
		TotalSpeed:  totalSpeed,
	}
	if changed != nil {
		cp := *changed
		ev.Task = &cp
	}
	return ev
}

func (m *Manager) emit(ev model.DownloadSummaryEvent) {
	if m.onProgress != nil {
		m.onProgress(ev)
	}
}

func (m *Manager) schedule() {
	for {
		m.mu.Lock()
		if m.closed || len(m.running) >= m.maxConcurrent {
			m.mu.Unlock()
			return
		}
		var nextID string
		for len(m.order) > 0 {
			cand := m.order[0]
			m.order = m.order[1:]
			t, ok := m.tasks[cand]
			if !ok || t.Status != model.DownloadStatusQueued {
				continue
			}
			nextID = cand
			break
		}
		if nextID == "" {
			m.mu.Unlock()
			return
		}
		t := m.tasks[nextID]
		ctx, cancel := context.WithCancel(context.Background())
		entry := &runningEntry{cancel: cancel}
		m.running[nextID] = entry
		t.Status = model.DownloadStatusDownloading
		t.ErrorMsg = ""
		t.SpeedBps = 0
		t.UpdatedAt = time.Now().UnixMilli()
		m.persistLocked(t)
		snap := *t
		ev := m.buildSummaryLocked(t)
		m.mu.Unlock()

		m.emit(ev)
		go m.runTask(ctx, entry, snap)
	}
}

// runTask 执行下载及退避重试，记录尝试和终态。
func (m *Manager) runTask(ctx context.Context, entry *runningEntry, snap model.DownloadTask) {
	defer func() {
		m.mu.Lock()
		delete(m.running, snap.ID)
		m.mu.Unlock()
		m.schedule()
	}()

	started := time.Now()
	var err error
	attempts := 0
	for {
		attempts++
		err = m.downloadOne(ctx, snap)
		m.mu.Lock()
		maxRetries := m.maxRetries
		m.mu.Unlock()
		if err == nil || ctx.Err() != nil || !isRetryableDownloadError(err) || attempts > maxRetries {
			break
		}
		delayIdx := attempts - 1
		if delayIdx >= len(retryBackoffDelays) {
			delayIdx = len(retryBackoffDelays) - 1
		}
		wait := retryBackoffDelays[delayIdx]
		m.mu.Lock()
		if t, ok := m.tasks[snap.ID]; ok {
			t.SpeedBps = 0
			t.ErrorMsg = fmt.Sprintf("网络波动，%d 秒后自动重试 (%d/%d)...", max(1, int(wait.Seconds())), attempts, maxRetries)
			t.UpdatedAt = time.Now().UnixMilli()
			ev := m.buildSummaryLocked(t)
			m.mu.Unlock()
			log.Printf("[AniKino][Download] retry task=%q attempt=%d maxRetries=%d waitMs=%d error=%s",
				snap.ID, attempts, maxRetries, wait.Milliseconds(), netproxy.DiagnosticError(err))
			m.emit(ev)
		} else {
			m.mu.Unlock()
			return
		}

		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(wait):
			m.mu.Lock()
			if t, ok := m.tasks[snap.ID]; ok {
				t.ErrorMsg = ""
				t.UpdatedAt = time.Now().UnixMilli()
				ev := m.buildSummaryLocked(t)
				m.mu.Unlock()
				m.emit(ev)
			} else {
				m.mu.Unlock()
				return
			}
			continue
		}
		break
	}

	m.mu.Lock()
	t, exists := m.tasks[snap.ID]
	if !exists {
		m.mu.Unlock()
		return
	}
	t.SpeedBps = 0
	t.UpdatedAt = time.Now().UnixMilli()

	var notifyTask *model.DownloadTask
	if err == nil {
		t.Status = model.DownloadStatusCompleted
		t.ErrorMsg = ""
		if t.TotalBytes > 0 {
			t.DownloadedBytes = t.TotalBytes
		}
		cp := *t
		notifyTask = &cp
	} else if errors.Is(err, context.Canceled) {
		switch entry.reason {
		case "cancel":
			m.mu.Unlock()
			return
		default:
			t.Status = model.DownloadStatusPaused
			t.ErrorMsg = ""
		}
	} else {
		t.Status = model.DownloadStatusFailed
		t.ErrorMsg = err.Error()
		cp := *t
		notifyTask = &cp
	}
	m.persistLocked(t)
	ev := m.buildSummaryLocked(t)
	status, downloaded, total, reason := t.Status, t.DownloadedBytes, t.TotalBytes, entry.reason
	m.mu.Unlock()

	log.Printf("[AniKino][Download] finished task=%q source=%q status=%s reason=%q attempts=%d elapsedMs=%d bytes=%d totalBytes=%d error=%s",
		snap.ID, snap.SourceID, status, reason, attempts, time.Since(started).Milliseconds(), downloaded, total, netproxy.DiagnosticError(err))
	m.emit(ev)
	if notifyTask != nil && m.onComplete != nil {
		m.onComplete(*notifyTask)
	}
}

func (m *Manager) downloadOne(ctx context.Context, snap model.DownloadTask) error {
	if m.resolver == nil {
		return errors.New("下载解析器未初始化")
	}
	target, err := m.resolver(ctx, snap)
	if err != nil {
		return err
	}
	err = m.downloadTarget(ctx, snap, target, false)
	if err != nil && ctx.Err() == nil && target.Recover != nil && netproxy.IsConnectionFailure(err) {
		if next, switched := target.Recover(ctx, err); switched {
			// 新入口可能返回另一份文件，收到有效响应后从头写入，避免拼接不兼容的内容。
			log.Printf("[AniKino][Download] failover task=%q mode=restart error=%s", snap.ID, netproxy.DiagnosticError(err))
			return m.downloadTarget(ctx, snap, next, true)
		}
	}
	return err
}

// downloadTarget 下载已解析的媒体，保留原线路的断点续传行为。
func (m *Manager) downloadTarget(ctx context.Context, snap model.DownloadTask, target ResolvedTarget, restart bool) error {
	if !target.CanDownload {
		return errors.New("服务端未开启允许下载权限")
	}
	if strings.TrimSpace(target.StreamURL) == "" {
		return errors.New("无法解析有效的媒体下载链接")
	}

	if err := os.MkdirAll(filepath.Dir(snap.SavePath), 0o755); err != nil {
		return fmt.Errorf("创建下载目录失败：%w", err)
	}

	// 同名成品文件冲突策略处理（auto / skip / overwrite）
	m.mu.Lock()
	policy := m.conflictPolicy
	m.mu.Unlock()
	var existingFileSize int64 = -1
	if info, statErr := os.Stat(snap.SavePath); statErr == nil && !info.IsDir() {
		existingFileSize = info.Size()
		if existingFileSize > 0 {
			if policy == "skip" || (policy == "auto" && snap.TotalBytes > 0 && existingFileSize == snap.TotalBytes) {
				if snap.TempPath != "" {
					_ = os.Remove(snap.TempPath)
				}
				m.updateProgress(snap.ID, existingFileSize, existingFileSize, 0, true)
				return nil
			}
		}
	}

	tempPath := snap.TempPath
	if tempPath == "" {
		tempPath = snap.SavePath + ".anikino.part"
	}

	var offset int64
	if st, err := os.Stat(tempPath); !restart && err == nil && !st.IsDir() {
		offset = st.Size()
		// 续传且已有数据大于 64 KB 时向前安全回退截断 64 KB，避免断电末尾半写脏块导致视频损坏
		if offset > resumeSafeBackoffBytes {
			safeOffset := offset - resumeSafeBackoffBytes
			if truncErr := os.Truncate(tempPath, safeOffset); truncErr == nil {
				offset = safeOffset
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.StreamURL, nil)
	if err != nil {
		return fmt.Errorf("构造下载请求失败：%w", err)
	}
	// 使用独立下载 User-Agent 与客户端标识，便于服务端/反代精细控制下载流量
	req.Header.Set("User-Agent", model.DownloadUserAgent())
	if target.Source.Type == model.SourceEmby || target.Source.Type == model.SourceJellyfin {
		tok := target.Source.Token
		if tok == "" {
			tok = target.Source.APIKey
		}
		req.Header.Set("X-Emby-Authorization", emby.DownloadAuthHeader(target.Source.Type, tok))
		if tok != "" {
			req.Header.Set("X-Emby-Token", tok)
		}
	} else if target.Source.Type == model.SourcePlex {
		req.Header.Set("X-Plex-Product", model.DownloadClientName)
		req.Header.Set("X-Plex-Version", model.CurrentAppVersion())
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	// 下载属于长连接流传输，Timeout 设为 0，由 ctx 控制取消与暂停
	proxyURL, skipTLS := target.Source.ActiveLineNetworkOptions()
	httpClient := netproxy.SharedHTTPClient(proxyURL, skipTLS, 0)
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("下载连接失败：%w", err)
	}
	defer resp.Body.Close()

	// 续传响应必须覆盖从请求偏移到文件末尾的完整区间。
	rangeTotal, validRange := downloadRangeTotal(resp, offset)
	if offset > 0 && (resp.StatusCode == http.StatusRequestedRangeNotSatisfiable ||
		(resp.StatusCode == http.StatusPartialContent && !validRange)) {
		log.Printf("[AniKino][Download] range_rejected task=%q offset=%d status=%d", snap.ID, offset, resp.StatusCode)
		_ = resp.Body.Close()
		offset = 0
		req2, err2 := http.NewRequestWithContext(ctx, http.MethodGet, target.StreamURL, nil)
		if err2 != nil {
			return err2
		}
		req2.Header = req.Header.Clone()
		req2.Header.Del("Range")
		resp, err = httpClient.Do(req2)
		if err != nil {
			return fmt.Errorf("重新下载失败：%w", err)
		}
		defer resp.Body.Close()
		rangeTotal, validRange = downloadRangeTotal(resp, offset)
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("下载失败（HTTP %d）", resp.StatusCode)}
	}
	if resp.StatusCode == http.StatusPartialContent && !validRange {
		return errors.New("下载失败：服务端返回的 Content-Range 不完整或不匹配")
	}

	// 若入队前未知文件大小，在收到响应 ContentLength 后再执行一次 auto 同大小跳过判定
	if policy == "auto" && existingFileSize > 0 && resp.StatusCode == http.StatusOK && resp.ContentLength > 0 && existingFileSize == resp.ContentLength {
		if tempPath != "" {
			_ = os.Remove(tempPath)
		}
		m.updateProgress(snap.ID, existingFileSize, existingFileSize, 0, true)
		return nil
	}

	var (
		fileFlags  = os.O_CREATE | os.O_WRONLY
		totalBytes = snap.TotalBytes
	)
	// 依据上游实际响应记录续传结果，包含忽略 Range 后从头下载的情况。
	if resp.StatusCode == http.StatusPartialContent && offset > 0 {
		log.Printf("[AniKino][Download] transfer task=%q mode=resume offset=%d status=%d", snap.ID, offset, resp.StatusCode)
		fileFlags |= os.O_APPEND
		totalBytes = rangeTotal
	} else {
		log.Printf("[AniKino][Download] transfer task=%q mode=restart requestedOffset=%d status=%d", snap.ID, offset, resp.StatusCode)
		offset = 0
		fileFlags |= os.O_TRUNC
		if resp.StatusCode == http.StatusPartialContent {
			totalBytes = rangeTotal
		} else if resp.ContentLength > 0 {
			totalBytes = resp.ContentLength
		}
	}

	f, err := os.OpenFile(tempPath, fileFlags, 0o644)
	if err != nil {
		return fmt.Errorf("打开临时文件失败：%w", err)
	}

	downloaded := offset
	m.updateProgress(snap.ID, downloaded, totalBytes, 0, true)

	buf := make([]byte, 128*1024)
	lastTick := time.Now()
	lastPersist := time.Now()
	lastBytes := downloaded
	windowStart := time.Now()
	var windowBytes int64

	var body io.Reader = resp.Body
	if resp.StatusCode == http.StatusPartialContent {
		// 最多写入声明区间的字节数，循环结束后再检查响应体是否确实结束。
		body = &io.LimitedReader{R: resp.Body, N: rangeTotal - offset}
	}
	for {
		n, readErr := body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				_ = f.Sync()
				_ = f.Close()
				return fmt.Errorf("写入本地文件失败：%w", wErr)
			}
			downloaded += int64(n)
			windowBytes += int64(n)

			// 轻量单任务限速（按当前活跃任务均分全局限速上限）
			limitBps := m.perTaskSpeedLimitBps()
			if limitBps > 0 {
				expected := time.Duration(float64(windowBytes) / float64(limitBps) * float64(time.Second))
				elapsed := time.Since(windowStart)
				if expected > elapsed {
					select {
					case <-ctx.Done():
						_ = f.Sync()
						_ = f.Close()
						m.updateProgress(snap.ID, downloaded, totalBytes, 0, true)
						return ctx.Err()
					case <-time.After(expected - elapsed):
					}
				}
				if time.Since(windowStart) >= time.Second {
					windowStart = time.Now()
					windowBytes = 0
				}
			}

			now := time.Now()
			if dt := now.Sub(lastTick); dt >= 350*time.Millisecond {
				speed := int64(float64(downloaded-lastBytes) / dt.Seconds())
				lastTick = now
				lastBytes = downloaded
				shouldPersist := now.Sub(lastPersist) >= progressPersistInterval
				if shouldPersist {
					lastPersist = now
				}
				m.updateProgress(snap.ID, downloaded, totalBytes, speed, shouldPersist)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			_ = f.Sync()
			_ = f.Close()
			m.updateProgress(snap.ID, downloaded, totalBytes, 0, true)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("读取视频流中断：%w", readErr)
		}
	}

	if resp.StatusCode == http.StatusPartialContent {
		if downloaded != rangeTotal {
			_ = f.Close()
			return fmt.Errorf("下载响应体长度不匹配：%w", io.ErrUnexpectedEOF)
		}
		if n, readErr := io.ReadFull(resp.Body, buf[:1]); n != 0 || !errors.Is(readErr, io.EOF) {
			_ = f.Close()
			return errors.New("下载失败：响应体超出 Content-Range 或读取未正常结束")
		}
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("同步文件落盘失败：%w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("保存文件失败：%w", err)
	}

	// 原子重命名落盘（Windows 下若目标已存在需先移除）
	_ = os.Remove(snap.SavePath)
	if err := os.Rename(tempPath, snap.SavePath); err != nil {
		return fmt.Errorf("移动成品文件失败：%w", err)
	}

	if totalBytes <= 0 {
		totalBytes = downloaded
	}
	m.updateProgress(snap.ID, downloaded, totalBytes, 0, true)

	// 可选同步下载匹配的外挂字幕至同目录同名文件
	if target.WithSubtitles && len(target.Subtitles) > 0 {
		m.downloadSubtitles(ctx, httpClient, target.Source, snap.SavePath, target.Subtitles)
	}
	return nil
}

// downloadRangeTotal 验证开放末尾的 Range 请求是否收到了正确的文件后缀。
func downloadRangeTotal(resp *http.Response, offset int64) (int64, bool) {
	if resp.StatusCode != http.StatusPartialContent {
		return 0, false
	}
	unit, span, _ := strings.Cut(strings.TrimSpace(resp.Header.Get("Content-Range")), " ")
	interval, size, _ := strings.Cut(span, "/")
	first, last, _ := strings.Cut(interval, "-")
	start, startErr := strconv.ParseInt(first, 10, 64)
	end, endErr := strconv.ParseInt(last, 10, 64)
	total, totalErr := strconv.ParseInt(size, 10, 64)
	return total, strings.EqualFold(unit, "bytes") && startErr == nil && endErr == nil && totalErr == nil &&
		start == offset && end >= start && total > 0 && end == total-1 &&
		(resp.ContentLength < 0 || resp.ContentLength == total-start)
}

// isRetryableDownloadError 判断下载错误是否属于可自动重试的网络/瞬时服务端波动。
func isRetryableDownloadError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	msg := err.Error()
	// 明确不可重试的业务/本地错误
	for _, fatal := range []string{
		"服务端未开启允许下载权限",
		"该播放源已隐藏",
		"未找到对应的",
		"无法解析有效",
		"创建下载目录失败",
		"打开临时文件失败",
		"写入本地文件失败",
		"同步文件落盘失败",
		"保存文件失败",
		"移动成品文件失败",
		"磁盘空间不足",
	} {
		if strings.Contains(msg, fatal) {
			return false
		}
	}
	// HTTP 4xx 客户端错误（除 429 限流外）不重试
	if strings.Contains(msg, "HTTP 4") && !strings.Contains(msg, "HTTP 429") {
		return false
	}
	return true
}

// isRetryablePlaceholder 保留边界
func (m *Manager) perTaskSpeedLimitBps() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.speedLimitBps <= 0 {
		return 0
	}
	active := len(m.running)
	if active < 1 {
		active = 1
	}
	return m.speedLimitBps / int64(active)
}

func (m *Manager) updateProgress(taskID string, downloaded, total, speed int64, persist bool) {
	m.mu.Lock()
	t, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return
	}
	t.DownloadedBytes = downloaded
	if total > 0 {
		t.TotalBytes = total
	}
	t.SpeedBps = speed
	t.UpdatedAt = time.Now().UnixMilli()
	if persist {
		m.persistLocked(t)
	}
	ev := m.buildSummaryLocked(t)
	m.mu.Unlock()
	m.emit(ev)
}

func (m *Manager) downloadSubtitles(ctx context.Context, httpClient *http.Client, src model.MediaSource, videoSavePath string, subs []model.SubtitleTrack) {
	baseNoExt := strings.TrimSuffix(videoSavePath, filepath.Ext(videoSavePath))
	used := make(map[string]int)
	for _, sub := range subs {
		if strings.TrimSpace(sub.URL) == "" {
			continue
		}
		ext := normalizeSubtitleFileExt(sub.Format)
		lang := SanitizeSegment(sub.Language)
		if lang == "" {
			lang = "sub"
		}
		key := lang + "." + ext
		used[key]++
		suffix := "." + lang + "." + ext
		if used[key] > 1 {
			suffix = fmt.Sprintf(".%s.%d.%s", lang, used[key], ext)
		}
		dst := baseNoExt + suffix

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, sub.URL, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", model.DownloadUserAgent())
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			tok := src.Token
			if tok == "" {
				tok = src.APIKey
			}
			if tok != "" {
				req.Header.Set("X-Emby-Token", tok)
			}
		} else if src.Type == model.SourcePlex && src.Token != "" {
			req.Header.Set("X-Plex-Token", src.Token)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode == http.StatusOK {
			if out, err := os.Create(dst); err == nil {
				_, _ = io.Copy(out, io.LimitReader(resp.Body, 20*1024*1024))
				_ = out.Close()
			}
		}
		_ = resp.Body.Close()
	}
}

// normalizeSubtitleFileExt 将服务端返回的字幕编码名规范化为播放器可识别的标准文件后缀。
func normalizeSubtitleFileExt(format string) string {
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(format)), ".")
	switch ext {
	case "", "subrip", "srt", "mov_text", "tx3g":
		return "srt"
	case "webvtt", "vtt":
		return "vtt"
	case "ass", "ssa", "sub", "idx", "lrc", "sup":
		return ext
	default:
		if len(ext) > 6 {
			return "srt"
		}
		return ext
	}
}
