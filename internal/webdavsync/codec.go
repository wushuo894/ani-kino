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
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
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

	zipManifestFile         = "manifest.json"
	zipEncryptedPayload     = "payload.enc"
	zipSourcesFile          = "sources.json"
	zipSettingsFile         = "settings.json"
	zipFavoritesFile        = "favorites.json"
	zipHistoryFile          = "watch_history.json"
	zipPlayedItemsFile      = "played_items.json"
	zipHistoryDeletionsFile = "watch_history_deletions.json"
)

var (
	// ErrEncryptionPasswordRequired 远端同步包已加密，但用户未填写同步密码。
	ErrEncryptionPasswordRequired = errors.New("远端同步数据已加密，请先填写同步加密密码")
	// ErrInvalidEncryptionPassword 同步密码错误或密文已损坏。
	ErrInvalidEncryptionPassword = errors.New("同步加密密码不正确或远端数据已损坏")
)

// SyncPayload 同步包实际载荷（不含本地目录源与本机硬件/路径专属设置）。
type SyncPayload struct {
	SchemaVersion    int                          `json:"schemaVersion"`
	AppVersion       string                       `json:"appVersion"`
	ExportedAt       int64                        `json:"exportedAt"`
	Sources          []model.MediaSource          `json:"sources"`
	Settings         model.AppSettings            `json:"settings"`
	Favorites        []model.FavoriteRecord       `json:"favorites"`
	WatchHistory     []model.WatchHistoryItem     `json:"watchHistory"`
	PlayedItems      []model.PlayedItemRecord     `json:"playedItems"`
	HistoryDeletions []model.WatchHistoryDeletion `json:"historyDeletions,omitempty"`
}

// Envelope 存放在 ZIP 内 manifest.json 的明文元信息与加密参数。
type Envelope struct {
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

	env := Envelope{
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
		rawJSON, err := json.Marshal(payload)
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
		if err := writeZipJSON(zw, zipSettingsFile, payload.Settings); err != nil {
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
		if len(payload.HistoryDeletions) > 0 {
			if err := writeZipJSON(zw, zipHistoryDeletionsFile, payload.HistoryDeletions); err != nil {
				_ = zw.Close()
				return nil, Envelope{}, err
			}
		}
	}

	if err := zw.Close(); err != nil {
		return nil, Envelope{}, fmt.Errorf("写入 ZIP 归档失败：%w", err)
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
		return Envelope{}, errors.New("ZIP 归档缺少 manifest.json，不是有效的 AniKino 同步包")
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
		return SyncPayload{}, Envelope{}, errors.New("ZIP 归档缺少 manifest.json，不是有效的 AniKino 同步包")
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
			return SyncPayload{}, env, errors.New("加密同步包缺少 payload.enc")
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
		var payload SyncPayload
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
	// v1.0.0 至 v1.0.5 的同步包只有色调映射开关，默认模式不能盖过该值。
	payload.Settings.HDRMode = ""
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
	// 旧快照可能没有删除模块，有该模块时须完整解析。
	deletions, err := readZipEntry(zr, zipHistoryDeletionsFile)
	if err == nil {
		err = json.Unmarshal(deletions, &payload.HistoryDeletions)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return SyncPayload{}, env, fmt.Errorf("同步包读取删除记录失败：%w", err)
	}
	return validateSyncPayload(payload, env)
}

// validateSyncPayload 核对清单统计，防止缺失的模块被当成空列表写回远端。
func validateSyncPayload(payload SyncPayload, env Envelope) (SyncPayload, Envelope, error) {
	if payload.SchemaVersion <= 0 || payload.SchemaVersion > CurrentSchemaVersion ||
		len(payload.Sources) != env.Stats.Sources || len(payload.Favorites) != env.Stats.Favorites ||
		len(payload.WatchHistory) != env.Stats.WatchHistory || len(payload.PlayedItems) != env.Stats.PlayedItems {
		return SyncPayload{}, env, errors.New("同步包内容与清单不一致")
	}
	payload.Settings.HDRMode = model.NormalizeHDRMode(payload.Settings.HDRMode, payload.Settings.HDRToneMapping)
	return payload, env, nil
}

// MergeDeviceLocalSettings 将远端通用设置应用到本机，但保留本机硬件、窗口与本地路径专属字段。
func MergeDeviceLocalSettings(local, remote model.AppSettings) model.AppSettings {
	merged := remote
	// 保留本机窗口布局与系统托盘相关状态
	merged.WindowWidth = local.WindowWidth
	merged.WindowHeight = local.WindowHeight
	merged.WindowX = local.WindowX
	merged.WindowY = local.WindowY
	merged.RememberWindowBounds = local.RememberWindowBounds
	// 保留本机硬件解码与本地路径/缓存专属配置
	merged.HwdecMode = local.HwdecMode
	merged.CacheMode = local.CacheMode
	merged.DemuxerCacheMB = local.DemuxerCacheMB
	merged.ScreenshotDir = local.ScreenshotDir
	merged.ImageCacheMaxMB = local.ImageCacheMaxMB
	// 若远端未配置主题（例如旧版空白字段），保留本机设置
	if strings.TrimSpace(merged.Theme) == "" {
		merged.Theme = local.Theme
	}
	if strings.TrimSpace(merged.AccentColor) == "" {
		merged.AccentColor = local.AccentColor
	}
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

func readZipEntry(zr *zip.Reader, name string) ([]byte, error) {
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(io.LimitReader(rc, 64<<20))
		}
	}
	return nil, os.ErrNotExist
}

func gzipCompress(data []byte) ([]byte, error) {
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

func gzipDecompress(data []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}
