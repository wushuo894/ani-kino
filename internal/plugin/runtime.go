package plugin

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const (
	defaultCallTimeout    = 20 * time.Second
	maxHTTPResponseBytes  = 16 << 20 // 单次插件 HTTP 响应上限 16 MiB
	defaultHTTPTimeoutSec = 15
)

// ImageProxyFunc 将需要带鉴权头的远端图片 URL 转换为本机回环图片代理 URL。
type ImageProxyFunc func(sourceID, rawURL string) string

// Runtime 封装单个插件的纯 Go JavaScript 沙箱（基于 dop251/goja），负责脚本加载、Bridge 注入与超时熔断。
type Runtime struct {
	pluginID   string
	pluginDir  string
	manifest   model.PluginManifest
	imageProxy ImageProxyFunc

	callCtx context.Context // VM 串行执行期间传给插件 HTTP 请求的取消信号
	mu      sync.Mutex
	vm      *goja.Runtime
	exports *goja.Object

	kv *runtimeKV
}

// runtimeKV 在同一插件的多个 VM 之间共享文件缓存及写锁。
type runtimeKV struct {
	mu   sync.RWMutex
	once sync.Once
	path string
	data map[string]string
}

// newRuntimeKV 创建延迟读取的插件 KV。
func newRuntimeKV(pluginDir string) *runtimeKV {
	return &runtimeKV{path: filepath.Join(pluginDir, ".kv.json"), data: make(map[string]string)}
}

// NewRuntime 创建并初始化插件 JS 沙箱，加载入口脚本并解析 module.exports。
func NewRuntime(manifest model.PluginManifest, pluginDir string, imageProxy ImageProxyFunc) (*Runtime, error) {
	return newRuntime(context.Background(), manifest, pluginDir, imageProxy, newRuntimeKV(pluginDir))
}

// newRuntime 创建独立 VM，可复用同一插件的 KV，也可在调用取消时停止初始化。
func newRuntime(ctx context.Context, manifest model.PluginManifest, pluginDir string, imageProxy ImageProxyFunc, kv *runtimeKV) (*Runtime, error) {
	entry := strings.TrimSpace(manifest.Entry)
	if entry == "" {
		entry = "index.js"
	}
	entryPath := filepath.Join(pluginDir, filepath.Clean(entry))
	rel, err := filepath.Rel(pluginDir, entryPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, fmt.Errorf("非法的插件入口路径：%s", entry)
	}
	raw, err := os.ReadFile(entryPath)
	if err != nil {
		return nil, fmt.Errorf("读取插件入口脚本失败（%s）：%w", entry, err)
	}

	rt := &Runtime{
		pluginID:   manifest.ID,
		pluginDir:  pluginDir,
		manifest:   manifest,
		imageProxy: imageProxy,
		kv:         kv,
	}
	kv.once.Do(kv.load)

	if err := rt.initVM(ctx, string(raw)); err != nil {
		return nil, err
	}
	return rt, nil
}

//go:embed shelf_pager.js
var shelfPagerScript string

func (r *Runtime) initVM(parent context.Context, scriptSrc string) error {
	vm := goja.New()
	vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))

	// CommonJS 风格 module / exports 容器
	moduleObj := vm.NewObject()
	exportsObj := vm.NewObject()
	_ = moduleObj.Set("exports", exportsObj)
	_ = vm.Set("module", moduleObj)
	_ = vm.Set("exports", exportsObj)

	// 注入受控宿主 Bridge：anikino 与 console
	r.injectBridge(vm)

	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		vm.Interrupt("插件初始化超时")
		close(interrupted)
	})
	// 初始化结束时先停掉回调。若回调已开始，等它写完中断再清理 VM。
	defer func() {
		if !stop() {
			<-interrupted
		}
		vm.ClearInterrupt()
	}()

	r.callCtx = ctx
	defer func() { r.callCtx = nil }()
	if r.manifest.SourceType != "" {
		if _, err := vm.RunScript("shelf_pager.js", shelfPagerScript); err != nil {
			return fmt.Errorf("初始化插件分页工具失败：%w", err)
		}
	}
	_, err := vm.RunString(scriptSrc)
	if err != nil {
		return fmt.Errorf("执行插件脚本失败：%w", err)
	}

	exportedVal := moduleObj.Get("exports")
	if exportedVal == nil || goja.IsUndefined(exportedVal) || goja.IsNull(exportedVal) {
		return errors.New("插件脚本未导出 module.exports 对象")
	}
	exportedObj := exportedVal.ToObject(vm)
	if exportedObj == nil {
		return errors.New("插件 module.exports 必须为对象")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	r.vm = vm
	r.exports = exportedObj
	return nil
}

// HasFunction 检查插件导出对象上是否存在指定名称的函数。
func (r *Runtime) HasFunction(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exports == nil {
		return false
	}
	v := r.exports.Get(name)
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return false
	}
	_, ok := goja.AssertFunction(v)
	return ok
}

// Call 调用插件导出函数，入参/出参均经 JSON 编解码保证类型安全，并受 ctx 超时熔断保护。
func (r *Runtime) Call(ctx context.Context, fnName string, out any, args ...any) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), defaultCallTimeout)
		defer cancel()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// 排队等待同一插件的调用可能已经被取消，避免再次进入 VM。
	if err := ctx.Err(); err != nil {
		return err
	}
	r.callCtx = ctx
	defer func() { r.callCtx = nil }()
	if r.vm == nil || r.exports == nil {
		return errors.New("插件运行时未初始化")
	}
	r.vm.ClearInterrupt()

	fnVal := r.exports.Get(fnName)
	if fnVal == nil || goja.IsUndefined(fnVal) || goja.IsNull(fnVal) {
		return fmt.Errorf("插件未实现方法：%s", fnName)
	}
	fn, ok := goja.AssertFunction(fnVal)
	if !ok {
		return fmt.Errorf("插件导出成员 %s 不是函数", fnName)
	}

	jsArgs := make([]goja.Value, 0, len(args))
	for _, arg := range args {
		b, err := json.Marshal(arg)
		if err != nil {
			return fmt.Errorf("序列化插件入参失败：%w", err)
		}
		var plain any
		if err := json.Unmarshal(b, &plain); err != nil {
			return err
		}
		jsArgs = append(jsArgs, r.vm.ToValue(plain))
	}

	// 退出时等待中断回调结束，防止前一次取消信号落到下一个关键词上。
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		r.vm.Interrupt("插件执行超时或已取消")
		close(interrupted)
	})
	res, err := fn(r.exports, jsArgs...)
	if !stop() {
		<-interrupted
	}
	r.vm.ClearInterrupt()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("插件 %s.%s 调用失败：%w", r.pluginID, fnName, err)
	}
	if out == nil || res == nil || goja.IsUndefined(res) || goja.IsNull(res) {
		return nil
	}

	raw := res.Export()
	b, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("序列化插件返回值失败：%w", err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("解析插件返回值失败：%w", err)
	}
	return nil
}

func (r *Runtime) injectBridge(vm *goja.Runtime) {
	anikinoObj := vm.NewObject()

	// 1. 日志 bridge
	logObj := vm.NewObject()
	_ = logObj.Set("info", func(call goja.FunctionCall) goja.Value {
		log.Printf("[AniKino][Plugin:%s] %s", r.pluginID, formatJSArgs(call.Arguments))
		return goja.Undefined()
	})
	_ = logObj.Set("warn", func(call goja.FunctionCall) goja.Value {
		log.Printf("[AniKino][Plugin:%s][WARN] %s", r.pluginID, formatJSArgs(call.Arguments))
		return goja.Undefined()
	})
	_ = logObj.Set("error", func(call goja.FunctionCall) goja.Value {
		log.Printf("[AniKino][Plugin:%s][ERROR] %s", r.pluginID, formatJSArgs(call.Arguments))
		return goja.Undefined()
	})
	_ = anikinoObj.Set("log", logObj)

	consoleObj := vm.NewObject()
	_ = consoleObj.Set("log", logObj.Get("info"))
	_ = consoleObj.Set("info", logObj.Get("info"))
	_ = consoleObj.Set("warn", logObj.Get("warn"))
	_ = consoleObj.Set("error", logObj.Get("error"))
	_ = vm.Set("console", consoleObj)

	// 2. HTTP bridge（受权限 permissions: ["http"] 约束，复用主程序代理策略）
	httpObj := vm.NewObject()
	_ = httpObj.Set("request", func(call goja.FunctionCall) goja.Value {
		if !r.hasPermission("http") {
			panic(vm.NewTypeError("插件未声明 http 权限"))
		}
		if len(call.Arguments) == 0 {
			panic(vm.NewTypeError("anikino.http.request 缺少请求参数"))
		}
		b, err := json.Marshal(call.Arguments[0].Export())
		if err != nil {
			panic(vm.NewGoError(err))
		}
		var reqOpts struct {
			Method         string            `json:"method"`
			URL            string            `json:"url"`
			Headers        map[string]string `json:"headers"`
			Body           string            `json:"body"`
			TimeoutMs      int               `json:"timeoutMs"`
			SkipTLSVerify  bool              `json:"skipTlsVerify"`
			FollowRedirect *bool             `json:"followRedirect"`
		}
		if err := json.Unmarshal(b, &reqOpts); err != nil {
			panic(vm.NewGoError(err))
		}
		method := strings.ToUpper(strings.TrimSpace(reqOpts.Method))
		if method == "" {
			method = http.MethodGet
		}
		targetURL := strings.TrimSpace(reqOpts.URL)
		if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
			panic(vm.NewTypeError("仅允许 http:// 或 https:// 请求"))
		}
		timeout := time.Duration(defaultHTTPTimeoutSec) * time.Second
		if reqOpts.TimeoutMs > 0 {
			if reqOpts.TimeoutMs > 60000 {
				reqOpts.TimeoutMs = 60000
			}
			timeout = time.Duration(reqOpts.TimeoutMs) * time.Millisecond
		}

		transport := netproxy.SharedTransport(reqOpts.SkipTLSVerify)
		client := &http.Client{
			Transport: transport,
			Timeout:   timeout,
		}
		if reqOpts.FollowRedirect != nil && !*reqOpts.FollowRedirect {
			client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			}
		}

		var bodyReader io.Reader
		if reqOpts.Body != "" {
			bodyReader = strings.NewReader(reqOpts.Body)
		}
		httpReq, err := http.NewRequestWithContext(r.callCtx, method, targetURL, bodyReader)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		for k, v := range reqOpts.Headers {
			key := strings.TrimSpace(k)
			if key == "" || strings.EqualFold(key, "User-Agent") {
				continue
			}
			httpReq.Header.Set(key, v)
		}
		// 强制锁定宿主 User-Agent，禁止插件覆盖或伪造 UA
		httpReq.Header.Set("User-Agent", model.UserAgent())

		resp, err := client.Do(httpReq)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		defer resp.Body.Close()

		data, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPResponseBytes))
		if err != nil {
			panic(vm.NewGoError(err))
		}

		respHeaders := make(map[string]string, len(resp.Header))
		for k, vals := range resp.Header {
			if len(vals) > 0 {
				if strings.EqualFold(k, "Set-Cookie") {
					respHeaders[strings.ToLower(k)] = strings.Join(vals, "\n")
				} else {
					respHeaders[strings.ToLower(k)] = strings.Join(vals, ", ")
				}
			}
		}

		finalURL := targetURL
		if resp.Request != nil && resp.Request.URL != nil {
			finalURL = resp.Request.URL.String()
		}

		return vm.ToValue(map[string]any{
			"status":   resp.StatusCode,
			"headers":  respHeaders,
			"body":     string(data),
			"finalUrl": finalURL,
		})
	})
	// 保留 HTTP 状态类型，宿主才能区分线路故障和登录或业务错误。
	_ = httpObj.Set("failStatus", func(code int, message string) {
		panic(vm.NewGoError(netproxy.HTTPStatusError{Code: code, Message: message}))
	})
	_ = anikinoObj.Set("http", httpObj)

	// 3. 加密与签名 bridge（覆盖常见 NAS 私有协议登录与签名）
	cryptoObj := vm.NewObject()
	_ = cryptoObj.Set("md5", func(s string) string {
		sum := md5.Sum([]byte(s))
		return hex.EncodeToString(sum[:])
	})
	_ = cryptoObj.Set("sha256", func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	})
	_ = cryptoObj.Set("hmacSha256", func(key, data string) string {
		mac := hmac.New(sha256.New, []byte(key))
		_, _ = mac.Write([]byte(data))
		return hex.EncodeToString(mac.Sum(nil))
	})
	_ = cryptoObj.Set("base64Encode", func(s string) string {
		return base64.StdEncoding.EncodeToString([]byte(s))
	})
	_ = cryptoObj.Set("base64Decode", func(s string) string {
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return string(raw)
	})
	_ = cryptoObj.Set("rsaEncryptPKCS1", func(pubPEM, plain string) string {
		block, _ := pem.Decode([]byte(pubPEM))
		if block == nil {
			panic(vm.NewTypeError("无效的 RSA 公钥 PEM"))
		}
		var pub *rsa.PublicKey
		if pkix, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
			if k, ok := pkix.(*rsa.PublicKey); ok {
				pub = k
			}
		}
		if pub == nil {
			if k, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
				pub = k
			}
		}
		if pub == nil {
			panic(vm.NewTypeError("无法解析 RSA 公钥"))
		}
		cipherBytes, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(plain))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return base64.StdEncoding.EncodeToString(cipherBytes)
	})
	_ = cryptoObj.Set("aesCbcEncrypt", func(keyStr, ivStr, plain string) string {
		block, err := aes.NewCipher([]byte(keyStr))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		iv := []byte(ivStr)
		if len(iv) != aes.BlockSize {
			panic(vm.NewTypeError("AES-CBC IV 长度必须为 16 字节"))
		}
		padded := pkcs7Pad([]byte(plain), aes.BlockSize)
		out := make([]byte, len(padded))
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, padded)
		return base64.StdEncoding.EncodeToString(out)
	})
	_ = cryptoObj.Set("aesCbcDecrypt", func(keyStr, ivStr, cipherB64 string) string {
		raw, err := base64.StdEncoding.DecodeString(cipherB64)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		block, err := aes.NewCipher([]byte(keyStr))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		iv := []byte(ivStr)
		if len(iv) != aes.BlockSize || len(raw)%aes.BlockSize != 0 {
			panic(vm.NewTypeError("无效的 AES-CBC 密文或 IV"))
		}
		out := make([]byte, len(raw))
		cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, raw)
		unpadded, err := pkcs7Unpad(out, aes.BlockSize)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return string(unpadded)
	})
	_ = cryptoObj.Set("uuid", func() string {
		var b [16]byte
		_, _ = rand.Read(b[:])
		b[6] = (b[6] & 0x0f) | 0x40
		b[8] = (b[8] & 0x3f) | 0x80
		return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	})
	_ = anikinoObj.Set("crypto", cryptoObj)

	// 4. 插件隔离 KV 缓存 bridge
	kvObj := vm.NewObject()
	_ = kvObj.Set("get", func(key string) string {
		r.kv.mu.RLock()
		defer r.kv.mu.RUnlock()
		return r.kv.data[key]
	})
	_ = kvObj.Set("set", func(key, val string) {
		r.kv.mu.Lock()
		r.kv.data[key] = val
		r.kv.saveLocked()
		r.kv.mu.Unlock()
	})
	_ = kvObj.Set("delete", func(key string) {
		r.kv.mu.Lock()
		delete(r.kv.data, key)
		r.kv.saveLocked()
		r.kv.mu.Unlock()
	})
	_ = anikinoObj.Set("kv", kvObj)

	// 5. 本地图片代理转换（让带鉴权头的远端海报/背景图安全走本机缓存代理）
	_ = anikinoObj.Set("imageProxyUrl", func(sourceID, rawURL string) string {
		if r.imageProxy != nil && strings.TrimSpace(rawURL) != "" {
			return r.imageProxy(sourceID, rawURL)
		}
		return rawURL
	})

	_ = vm.Set("anikino", anikinoObj)
}

func (r *Runtime) hasPermission(perm string) bool {
	for _, p := range r.manifest.Permissions {
		if strings.EqualFold(strings.TrimSpace(p), perm) {
			return true
		}
	}
	return false
}

// load 由 sync.Once 在第一个 VM 启动时读取持久化 KV。
func (kv *runtimeKV) load() {
	raw, err := os.ReadFile(kv.path)
	if err != nil {
		return
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) == nil && m != nil {
		kv.data = m
	}
}

// saveLocked 在持有写锁时写入共享 KV 快照。
func (kv *runtimeKV) saveLocked() {
	b, err := json.MarshalIndent(kv.data, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(kv.path, b, 0o600)
}

func formatJSArgs(args []goja.Value) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		if a == nil || goja.IsUndefined(a) {
			parts = append(parts, "undefined")
			continue
		}
		parts = append(parts, a.String())
	}
	return strings.Join(parts, " ")
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	pad := blockSize - len(data)%blockSize
	return append(data, bytes.Repeat([]byte{byte(pad)}, pad)...)
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("invalid padding length")
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > blockSize || pad > len(data) {
		return nil, errors.New("invalid padding byte")
	}
	for i := len(data) - pad; i < len(data); i++ {
		if int(data[i]) != pad {
			return nil, errors.New("corrupt padding")
		}
	}
	return data[:len(data)-pad], nil
}
