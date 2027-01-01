package webdavsync

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	// 同步归档、单个 ZIP 条目及解压后的加密载荷沿用 64 MiB 读取上限。
	maxSyncBytes = 64 << 20
	// CurrentSchemaVersion 当前 WebDAV 同步归档格式版本号。
	CurrentSchemaVersion = 2
	// SyncFileName 远端主同步文件名（标准 ZIP 包）。
	SyncFileName = "anikino-sync.zip"
	// SnapshotsDirName 远端历史快照子目录名。
	SnapshotsDirName = "snapshots"
	// pbkdf2Iterations PBKDF2-SHA256 派生迭代次数。
	pbkdf2Iterations = 100000
	// pbkdf2SaltLen 随机盐长度（字节）。
	pbkdf2SaltLen = 16

	zipManifestFile          = "manifest.json"
	zipEncryptedPayload      = "payload.enc"
	zipSourcesFile           = "sources.json"
	zipSettingsFile          = "settings.json"
	zipFavoritesFile         = "favorites.json"
	zipHistoryFile           = "watch_history.json"
	zipPlayedItemsFile       = "played_items.json"
	zipHistoryDeletionsFile  = "watch_history_deletions.json"
	zipSourceDeletionsFile   = "source_deletions.json"
	zipSourceRestoresFile    = "source_restores.json"
	zipFavoriteDeletionsFile = "favorite_deletions.json"
)

var (
	errSyncTooLarge = errors.New("同步文件或解压后的数据超过 64 MiB 限制")
	// ErrEncryptionPasswordRequired 远端同步包已加密，但用户未填写同步密码。
	ErrEncryptionPasswordRequired = errors.New("远端同步数据已加密，请先填写同步加密密码")
	// ErrInvalidEncryptionPassword 同步密码错误或密文已损坏。
	ErrInvalidEncryptionPassword = errors.New("同步加密密码不正确或远端数据已损坏")
)

// SyncPayload 同步包实际载荷（不含本地目录源与本机硬件/路径专属设置）。
type SyncPayload struct {
	SchemaVersion     int                          `json:"schemaVersion"`
	AppVersion        string                       `json:"appVersion"`
	ExportedAt        int64                        `json:"exportedAt"`
	Sources           []model.MediaSource          `json:"sources"`
	Settings          model.AppSettings            `json:"settings"`
	Favorites         []model.FavoriteRecord       `json:"favorites"`
	WatchHistory      []model.WatchHistoryItem     `json:"watchHistory"`
	PlayedItems       []model.PlayedItemRecord     `json:"playedItems"`
	HistoryDeletions  []model.WatchHistoryDeletion `json:"historyDeletions,omitempty"`
	SourceDeletions   []model.SourceDeletion       `json:"sourceDeletions,omitempty"`
	SourceRestores    map[string]int64             `json:"sourceRestores,omitempty"`
	FavoriteDeletions []model.FavoriteDeletion     `json:"favoriteDeletions,omitempty"`
}

// changeCounts 校验可选模块，兼容未在清单中记录这些数量的旧包。
type changeCounts struct {
	HistoryDeletions  int `json:"historyDeletions"`
	SourceDeletions   int `json:"sourceDeletions"`
	SourceRestores    int `json:"sourceRestores"`
	FavoriteDeletions int `json:"favoriteDeletions"`
}

// changes 让打包和校验共用相同的操作计数。
func (p *SyncPayload) changes() changeCounts {
	return changeCounts{
		HistoryDeletions: len(p.HistoryDeletions), SourceDeletions: len(p.SourceDeletions),
		SourceRestores: len(p.SourceRestores), FavoriteDeletions: len(p.FavoriteDeletions),
	}
}

// Envelope 存放在 ZIP 内 manifest.json 的明文元信息与加密参数。
type Envelope struct {
	Changes       *changeCounts          `json:"changes,omitempty"`
	SchemaVersion int                    `json:"schemaVersion"`
	AppVersion    string                 `json:"appVersion"`
	DeviceName    string                 `json:"deviceName"`
	UpdatedAt     int64                  `json:"updatedAt"`
	Encrypted     bool                   `json:"encrypted"`
	Compression   string                 `json:"compression"`          // zip | gzip
	KDF           string                 `json:"kdf,omitempty"`        // pbkdf2-sha256
	Iterations    int                    `json:"iterations,omitempty"` // 100000
	Salt          string                 `json:"salt,omitempty"`       // base64
	Nonce         string                 `json:"nonce,omitempty"`      // base64
	Stats         model.SyncPayloadStats `json:"stats"`
}

// EncodeEnvelope 将同步载荷打包为标准 ZIP 字节流。
// - 明文模式：ZIP 内含 manifest.json 及按模块拆分的 sources/settings/favorites/watch_history/played_items.json（Deflate 压缩）。
// - 加密模式：ZIP 内含明文 manifest.json 与经 gzip + AES-256-GCM 加密的 payload.enc。
func EncodeEnvelope(payload SyncPayload, appVersion, encryptionPassword string) ([]byte, Envelope, error) {
	payload.WatchHistory = portableWatchHistory(payload.WatchHistory)
	settings, err := marshalCloudSettings(payload.Settings)
	if err != nil {
		return nil, Envelope{}, fmt.Errorf("序列化同步设置失败：%w", err)
	}
	now := time.Now().UnixMilli()
	if payload.SchemaVersion <= 0 {
		payload.SchemaVersion = CurrentSchemaVersion
	}
	if payload.ExportedAt <= 0 {
		payload.ExportedAt = now
	}
	if payload.AppVersion == "" {
		payload.AppVersion = appVersion
	}

	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "AniKino-Desktop"
	}

	changes := payload.changes()
	env := Envelope{
		Changes:       &changes,
		SchemaVersion: CurrentSchemaVersion,
		AppVersion:    appVersion,
		DeviceName:    host,
		UpdatedAt:     now,
		Stats: model.SyncPayloadStats{
			Sources:      len(payload.Sources),
			Favorites:    len(payload.Favorites),
			WatchHistory: len(payload.WatchHistory),
			PlayedItems:  len(payload.PlayedItems),
		},
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	pwd := strings.TrimSpace(encryptionPassword)
	if pwd != "" {
		// 加密和明文归档使用同一份剔除设备字段的设置 JSON。
		rawJSON, err := json.Marshal(struct {
			SyncPayload
			Settings json.RawMessage `json:"settings"`
		}{SyncPayload: payload, Settings: settings})
		if err != nil {
			_ = zw.Close()
			return nil, Envelope{}, fmt.Errorf("序列化同步数据失败：%w", err)
		}
		compressed, err := gzipCompress(rawJSON)
		if err != nil {
			_ = zw.Close()
			return nil, Envelope{}, fmt.Errorf("压缩同步数据失败：%w", err)
		}
		salt := make([]byte, pbkdf2SaltLen)
		if _, err := io.ReadFull(rand.Reader, salt); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, fmt.Errorf("生成加密盐失败：%w", err)
		}
		key, err := pbkdf2.Key(sha256.New, pwd, salt, pbkdf2Iterations, 32)
		if err != nil {
			_ = zw.Close()
			return nil, Envelope{}, fmt.Errorf("派生加密密钥失败：%w", err)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			_ = zw.Close()
			return nil, Envelope{}, fmt.Errorf("初始化加密器失败：%w", err)
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			_ = zw.Close()
			return nil, Envelope{}, fmt.Errorf("初始化 GCM 失败：%w", err)
		}
		nonce := make([]byte, gcm.NonceSize())
		if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, fmt.Errorf("生成随机 Nonce 失败：%w", err)
		}
		ciphertext := gcm.Seal(nil, nonce, compressed, nil)

		env.Encrypted = true
		env.Compression = "gzip"
		env.KDF = "pbkdf2-sha256"
		env.Iterations = pbkdf2Iterations
		env.Salt = base64.StdEncoding.EncodeToString(salt)
		env.Nonce = base64.StdEncoding.EncodeToString(nonce)

		if err := writeZipJSON(zw, zipManifestFile, env); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, err
		}
		// 密文已先 gzip 压缩，使用 Store 避免二次无效压缩
		if err := writeZipBytes(zw, zipEncryptedPayload, ciphertext, zip.Store); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, err
		}
	} else {
		env.Encrypted = false
		env.Compression = "zip"

		if err := writeZipJSON(zw, zipManifestFile, env); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, err
		}
		if err := writeZipJSON(zw, zipSourcesFile, payload.Sources); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, err
		}
		if err := writeZipJSON(zw, zipSettingsFile, settings); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, err
		}
		if err := writeZipJSON(zw, zipFavoritesFile, payload.Favorites); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, err
		}
		if err := writeZipJSON(zw, zipHistoryFile, payload.WatchHistory); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, err
		}
		if err := writeZipJSON(zw, zipPlayedItemsFile, payload.PlayedItems); err != nil {
			_ = zw.Close()
			return nil, Envelope{}, err
		}
		// 作为可选模块写入，旧版本仍可读取原有模块。
		for _, part := range []struct {
			name string
			data any
			size int
		}{
			{zipHistoryDeletionsFile, payload.HistoryDeletions, len(payload.HistoryDeletions)},
			{zipSourceDeletionsFile, payload.SourceDeletions, len(payload.SourceDeletions)},
			{zipSourceRestoresFile, payload.SourceRestores, len(payload.SourceRestores)},
			{zipFavoriteDeletionsFile, payload.FavoriteDeletions, len(payload.FavoriteDeletions)},
		} {
			if part.size == 0 {
				continue
			}
			if err := writeZipJSON(zw, part.name, part.data); err != nil {
				_ = zw.Close()
				return nil, Envelope{}, err
			}
		}
	}

	if err := zw.Close(); err != nil {
		return nil, Envelope{}, fmt.Errorf("写入 ZIP 归档失败：%w", err)
	}
	// 拒绝写出下次同步无法完整读取的归档。
	if buf.Len() > maxSyncBytes {
		return nil, Envelope{}, errSyncTooLarge
	}
	return buf.Bytes(), env, nil
}

// PeekEnvelope 仅解析远端同步 ZIP 包内的 manifest.json 明文元信息（无需同步密码）。
func PeekEnvelope(raw []byte) (Envelope, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return Envelope{}, fmt.Errorf("远端同步文件不是有效的 ZIP 归档：%w", err)
	}
	manifestBytes, err := readZipEntry(zr, zipManifestFile)
	if err != nil {
		return Envelope{}, fmt.Errorf("同步包读取 manifest.json 失败：%w", err)
	}
	var env Envelope
	if err := json.Unmarshal(manifestBytes, &env); err != nil {
		return Envelope{}, fmt.Errorf("解析 manifest.json 失败：%w", err)
	}
	if env.SchemaVersion <= 0 {
		return Envelope{}, errors.New("不是有效的 AniKino WebDAV 同步包")
	}
	return env, nil
}

// DecodeEnvelope 解析并（如已加密）解密远端同步 ZIP 包。
func DecodeEnvelope(raw []byte, encryptionPassword string) (SyncPayload, Envelope, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return SyncPayload{}, Envelope{}, fmt.Errorf("远端同步文件不是有效的 ZIP 归档：%w", err)
	}
	manifestBytes, err := readZipEntry(zr, zipManifestFile)
	if err != nil {
		return SyncPayload{}, Envelope{}, fmt.Errorf("同步包读取 manifest.json 失败：%w", err)
	}
	var env Envelope
	if err := json.Unmarshal(manifestBytes, &env); err != nil {
		return SyncPayload{}, Envelope{}, fmt.Errorf("解析 manifest.json 失败：%w", err)
	}
	if env.SchemaVersion <= 0 {
		return SyncPayload{}, Envelope{}, errors.New("不是有效的 AniKino WebDAV 同步包")
	}

	// 不自动把未知版本或时间戳损坏的同步包当作旧数据覆盖。
	if env.SchemaVersion > CurrentSchemaVersion || env.UpdatedAt <= 0 {
		return SyncPayload{}, env, errors.New("同步包版本不受支持或更新时间无效")
	}
	if env.Encrypted {
		pwd := strings.TrimSpace(encryptionPassword)
		if pwd == "" {
			return SyncPayload{}, env, ErrEncryptionPasswordRequired
		}
		cipherBlob, err := readZipEntry(zr, zipEncryptedPayload)
		if err != nil {
			return SyncPayload{}, env, fmt.Errorf("同步包读取 payload.enc 失败：%w", err)
		}
		salt, err := base64.StdEncoding.DecodeString(env.Salt)
		if err != nil || len(salt) == 0 {
			return SyncPayload{}, env, ErrInvalidEncryptionPassword
		}
		nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
		if err != nil || len(nonce) == 0 {
			return SyncPayload{}, env, ErrInvalidEncryptionPassword
		}
		iters := env.Iterations
		if iters <= 0 {
			iters = pbkdf2Iterations
		}
		key, err := pbkdf2.Key(sha256.New, pwd, salt, iters, 32)
		if err != nil {
			return SyncPayload{}, env, fmt.Errorf("派生解密密钥失败：%w", err)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return SyncPayload{}, env, fmt.Errorf("初始化解密器失败：%w", err)
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return SyncPayload{}, env, fmt.Errorf("初始化 GCM 失败：%w", err)
		}
		if len(nonce) != gcm.NonceSize() {
			return SyncPayload{}, env, ErrInvalidEncryptionPassword
		}
		plain, err := gcm.Open(nil, nonce, cipherBlob, nil)
		if err != nil {
			return SyncPayload{}, env, ErrInvalidEncryptionPassword
		}
		if env.Compression == "gzip" {
			decompressed, err := gzipDecompress(plain)
			if err != nil {
				return SyncPayload{}, env, fmt.Errorf("解压同步数据失败：%w", err)
			}
			plain = decompressed
		}
		payload := SyncPayload{
			Settings: model.DefaultSettings(),
		}
		if err := json.Unmarshal(plain, &payload); err != nil {
			return SyncPayload{}, env, fmt.Errorf("反序列化同步载荷失败：%w", err)
		}
		return validateSyncPayload(payload, env)
	}

	// 明文 ZIP 模式：按模块读取 JSON 文件
	payload := SyncPayload{
		SchemaVersion: env.SchemaVersion,
		AppVersion:    env.AppVersion,
		ExportedAt:    env.UpdatedAt,
		Settings:      model.DefaultSettings(),
	}
	// 当前格式始终写入五个模块；缺失或解析失败时禁止以空数据继续合并。
	for _, part := range []struct {
		name string
		dest any
	}{
		{zipSourcesFile, &payload.Sources}, {zipSettingsFile, &payload.Settings},
		{zipFavoritesFile, &payload.Favorites}, {zipHistoryFile, &payload.WatchHistory},
		{zipPlayedItemsFile, &payload.PlayedItems},
	} {
		b, err := readZipEntry(zr, part.name)
		if err != nil {
			return SyncPayload{}, env, fmt.Errorf("同步包读取 %s 失败：%w", part.name, err)
		}
		if part.name == zipSettingsFile && string(bytes.TrimSpace(b)) == "null" {
			return SyncPayload{}, env, errors.New("同步包设置为空")
		}
		if err := json.Unmarshal(b, part.dest); err != nil {
			return SyncPayload{}, env, fmt.Errorf("同步包解析 %s 失败：%w", part.name, err)
		}
	}
	// 删除和恢复记录在旧包里可缺省，存在时必须完整解析。
	for _, part := range []struct {
		name string
		dest any
	}{
		{zipHistoryDeletionsFile, &payload.HistoryDeletions},
		{zipSourceDeletionsFile, &payload.SourceDeletions},
		{zipSourceRestoresFile, &payload.SourceRestores},
		{zipFavoriteDeletionsFile, &payload.FavoriteDeletions},
	} {
		raw, err := readZipEntry(zr, part.name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = json.Unmarshal(raw, part.dest)
		}
		if err != nil {
			return SyncPayload{}, env, fmt.Errorf("同步包读取 %s 失败：%w", part.name, err)
		}
	}
	return validateSyncPayload(payload, env)
}

// validateSyncPayload 核对清单统计，防止缺失的模块被当成空列表写回远端。
func validateSyncPayload(payload SyncPayload, env Envelope) (SyncPayload, Envelope, error) {
	if payload.SchemaVersion <= 0 || payload.SchemaVersion > CurrentSchemaVersion ||
		(env.Changes != nil && *env.Changes != payload.changes()) ||
		len(payload.Sources) != env.Stats.Sources || len(payload.Favorites) != env.Stats.Favorites ||
		len(payload.WatchHistory) != env.Stats.WatchHistory || len(payload.PlayedItems) != env.Stats.PlayedItems {
		return SyncPayload{}, env, errors.New("同步包内容与清单不一致")
	}
	payload.Settings.HDRMode = model.NormalizeHDRMode(payload.Settings.HDRMode)
	payload.WatchHistory = portableWatchHistory(payload.WatchHistory)
	return payload, env, nil
}

// portableWatchHistory 统一新旧同步包的图片引用，保留调用方的本机历史快照。
func portableWatchHistory(history []model.WatchHistoryItem) []model.WatchHistoryItem {
	result := slices.Clone(history)
	for i := range result {
		result[i].PosterURL = model.PortableHistoryImageURL(result[i].PosterURL)
		result[i].BackdropURL = model.PortableHistoryImageURL(result[i].BackdropURL)
	}
	return result
}

// deviceSettingsFields 通过同一份字段声明控制上传和恢复，避免两边的设备配置范围不一致。
var deviceSettingsFields = func() map[string]int {
	settingsType := reflect.TypeFor[model.AppSettings]()
	fields := make(map[string]int)
	for i := range settingsType.NumField() {
		field := settingsType.Field(i)
		if field.Tag.Get("cloud") == "local" {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			fields[name] = i
		}
	}
	return fields
}()

// marshalCloudSettings 省略本机字段，普通本机设置和 JSON 配置备份继续使用完整的结构。
func marshalCloudSettings(settings model.AppSettings) (json.RawMessage, error) {
	raw, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	var shared map[string]json.RawMessage
	if err := json.Unmarshal(raw, &shared); err != nil {
		return nil, err
	}
	for name := range deviceSettingsFields {
		delete(shared, name)
	}
	return json.Marshal(shared)
}

// copyDeviceSettings 让变更检测和云端合并使用与上传相同的本机字段清单。
func copyDeviceSettings(dst *model.AppSettings, local model.AppSettings) {
	localFields := reflect.ValueOf(local)
	mergedFields := reflect.ValueOf(dst).Elem()
	for _, index := range deviceSettingsFields {
		mergedFields.Field(index).Set(localFields.Field(index))
	}
}

// CloudSettingsChanged 在副本中忽略快捷键等设备专属字段，避免仅修改本机设置时触发上传。
func CloudSettingsChanged(before, after model.AppSettings) bool {
	copyDeviceSettings(&after, before)
	return !reflect.DeepEqual(before, after)
}

// MergeDeviceLocalSettings 应用远端通用设置，旧快照里的设备专属字段也以本机配置为准。
func MergeDeviceLocalSettings(local, remote model.AppSettings) model.AppSettings {
	merged := remote
	copyDeviceSettings(&merged, local)
	// 若远端未配置主题（例如旧版空白字段），保留本机设置
	if strings.TrimSpace(merged.Theme) == "" {
		merged.Theme = local.Theme
	}
	if strings.TrimSpace(merged.AccentColor) == "" {
		merged.AccentColor = local.AccentColor
	}
	return merged
}

func isLocalShelfKey(key string, localSourceIDs map[string]struct{}) bool {
	if len(localSourceIDs) == 0 {
		return false
	}
	sourceID, _, ok := strings.Cut(key, ":")
	if !ok || sourceID == "" {
		return false
	}
	_, isLocal := localSourceIDs[sourceID]
	return isLocal
}

func filterOutLocalShelfKeys(keys []string, localSourceIDs map[string]struct{}) []string {
	out := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if k == "" || isLocalShelfKey(k, localSourceIDs) {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

func mergeShelfKeysPreservingLocal(remoteKeys, localKeys []string, localSourceIDs map[string]struct{}) []string {
	out := filterOutLocalShelfKeys(remoteKeys, localSourceIDs)
	if len(localSourceIDs) == 0 {
		return out
	}
	seen := make(map[string]struct{}, len(out)+len(localKeys))
	for _, k := range out {
		seen[k] = struct{}{}
	}
	for _, k := range localKeys {
		if k == "" || !isLocalShelfKey(k, localSourceIDs) {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

// StripLocalShelfSettings 打包上传前剔除本地目录播放源的排序与显隐 key，避免污染其他设备。
func StripLocalShelfSettings(cfg model.AppSettings, localSourceIDs map[string]struct{}) model.AppSettings {
	cfg.HomeShelfOrder = filterOutLocalShelfKeys(cfg.HomeShelfOrder, localSourceIDs)
	cfg.HomeHiddenShelves = filterOutLocalShelfKeys(cfg.HomeHiddenShelves, localSourceIDs)
	if cfg.HomeHiddenMediaShelves != nil {
		cfg.HomeHiddenMediaShelves = filterOutLocalShelfKeys(cfg.HomeHiddenMediaShelves, localSourceIDs)
	}
	cfg.HistoryHiddenShelves = filterOutLocalShelfKeys(cfg.HistoryHiddenShelves, localSourceIDs)
	cfg.ContinueHiddenShelves = filterOutLocalShelfKeys(cfg.ContinueHiddenShelves, localSourceIDs)
	cfg.SearchHiddenShelves = filterOutLocalShelfKeys(cfg.SearchHiddenShelves, localSourceIDs)
	cfg.RelatedHiddenShelves = filterOutLocalShelfKeys(cfg.RelatedHiddenShelves, localSourceIDs)
	cfg.HeroExcludedShelves = filterOutLocalShelfKeys(cfg.HeroExcludedShelves, localSourceIDs)
	return cfg
}

// MergeDeviceLocalShelfSettings 合并远端媒体库排序与显隐设置时，保留本机本地目录源的原有配置。
func MergeDeviceLocalShelfSettings(merged, local model.AppSettings, localSourceIDs map[string]struct{}) model.AppSettings {
	// 兼容旧版同步包：未提供「我的媒体」隐藏列表时，继承远端海报行隐藏列表的非本地部分。
	remoteMediaHidden := merged.HomeHiddenMediaShelves
	if remoteMediaHidden == nil {
		remoteMediaHidden = merged.HomeHiddenShelves
	}
	merged.HomeShelfOrder = mergeShelfKeysPreservingLocal(merged.HomeShelfOrder, local.HomeShelfOrder, localSourceIDs)
	merged.HomeHiddenShelves = mergeShelfKeysPreservingLocal(merged.HomeHiddenShelves, local.HomeHiddenShelves, localSourceIDs)
	merged.HomeHiddenMediaShelves = mergeShelfKeysPreservingLocal(remoteMediaHidden, local.HomeHiddenMediaShelves, localSourceIDs)
	merged.HistoryHiddenShelves = mergeShelfKeysPreservingLocal(merged.HistoryHiddenShelves, local.HistoryHiddenShelves, localSourceIDs)
	merged.ContinueHiddenShelves = mergeShelfKeysPreservingLocal(merged.ContinueHiddenShelves, local.ContinueHiddenShelves, localSourceIDs)
	merged.SearchHiddenShelves = mergeShelfKeysPreservingLocal(merged.SearchHiddenShelves, local.SearchHiddenShelves, localSourceIDs)
	merged.RelatedHiddenShelves = mergeShelfKeysPreservingLocal(merged.RelatedHiddenShelves, local.RelatedHiddenShelves, localSourceIDs)
	merged.HeroExcludedShelves = mergeShelfKeysPreservingLocal(merged.HeroExcludedShelves, local.HeroExcludedShelves, localSourceIDs)
	return merged
}

func writeZipJSON(zw *zip.Writer, name string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("编码 %s 失败：%w", name, err)
	}
	return writeZipBytes(zw, name, raw, zip.Deflate)
}

func writeZipBytes(zw *zip.Writer, name string, data []byte, method uint16) error {
	if len(data) > maxSyncBytes {
		return fmt.Errorf("%s：%w", name, errSyncTooLarge)
	}
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   method,
		Modified: time.Now(),
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return fmt.Errorf("创建 ZIP 条目 %s 失败：%w", name, err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("写入 ZIP 条目 %s 失败：%w", name, err)
	}
	return nil
}

// readSyncData 多读一字节区分恰好到达上限和超限，严禁将截断内容当作完整同步数据。
func readSyncData(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(data)) > limit {
		return nil, errSyncTooLarge
	}
	return data, err
}

// readZipEntry 先根据声明大小快速拒绝，再按实际解压字节数限制读取。
func readZipEntry(zr *zip.Reader, name string) ([]byte, error) {
	for _, f := range zr.File {
		if f.Name == name {
			if f.UncompressedSize64 > maxSyncBytes {
				return nil, errSyncTooLarge
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return readSyncData(rc, maxSyncBytes)
		}
	}
	return nil, os.ErrNotExist
}

// gzipCompress 写入前使用与解压端相同的大小约束。
func gzipCompress(data []byte) ([]byte, error) {
	if len(data) > maxSyncBytes {
		return nil, errSyncTooLarge
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// gzipDecompress 限制解压后总字节数，包括串联的 gzip 数据流。
func gzipDecompress(data []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return readSyncData(zr, maxSyncBytes)
}
