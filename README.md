<p align="center">
  <img src="./resources/icon.png" alt="AniKino" width="112" height="112" />
</p>

<h1 align="center">AniKino</h1>

<p align="center">
  面向动漫与影视爱好者的多源影院级桌面媒体库与播放器<br/>
  基于 <strong>Go + MyGo (零 cgo) + Vue 3 + AVPlayer / libmpv</strong> 构建，原生支持 macOS / Windows / Linux
</p>

<p align="center">
  <a href="https://ani-kino.wushuo.top"><img src="https://img.shields.io/badge/Website-ani--kino.wushuo.top-4f46e5" alt="Website" /></a>
  <a href="https://ani-kino.wushuo.top/docs/getting-started"><img src="https://img.shields.io/badge/Docs-使用文档-4f46e5" alt="Docs" /></a>
  <a href="https://ani-kino-plugins-sources.wushuo.top/"><img src="https://img.shields.io/badge/Plugins-插件商店-6366f1" alt="Plugins" /></a>
  <a href="https://github.com/wushuo894/ani-kino/releases"><img src="https://img.shields.io/github/v/release/wushuo894/ani-kino?color=4f46e5&label=Release" alt="Release" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-CC%20BY--NC--ND%204.0-4f46e5" alt="License: CC BY-NC-ND 4.0" /></a>
  <img src="https://img.shields.io/badge/Platform-macOS%20%7C%20Windows%20%7C%20Linux-6366f1" alt="Platform" />
</p>

---

## 核心特性

### 1. 统一多源媒体库
- **Emby / Jellyfin**：支持账号密码与 API Key 认证、自签名 HTTPS 放行、多线路测速与故障切换、全库搜索、收藏与观看进度双向同步、外挂/内封字幕及多版本切换。
- **Plex**：支持手动 `X-Plex-Token` 和网页 PIN 授权后选择服务器，支持电影/剧集库、继续观看、多版本、外挂字幕、演职员表与已看同步。
- **OpenList / WebDAV / SMB / NFS 与本地目录**：支持直接挂载网盘、局域网 NAS 或本机硬盘，按文件夹自动拆分为独立媒体库；兼容本地 `tvshow.nfo` / `movie.nfo` / 单集 `.nfo`，并支持开启**在线自动刮削与多源字段混合补全**（内置 TMDB，可按库独立配置 Bangumi、AniList、TheTVDB、TVmaze、MyAnimeList、Fanart.tv 插件优先级）。
- **ANI-RSS 与播放源插件**：内置 ANI-RSS 追番时间表与订阅直链播放；可在「设置 → 插件与商店」安装飞牛影视、极空间、IPTV、夸克网盘等播放源插件。
- **跨源合并与切换**：继续观看、搜索、收藏和观看记录可合并同一作品。详情页发现其他播放源也有该作品时，可直接切换。默认开启跨源合并，可在「设置 → 外观与首页」关闭。
- **大媒体库浏览**：按滚动位置分页加载，支持海报、缩略图、徽标和横幅视图。图片样式与标题首字母跳转随播放源能力提供，文件夹支持网格和列表。
- **首页持久化缓存与本地图片代理**：远端海报与剧照自动写入磁盘缓存，再次启动时优先显示缓存内容，并在后台刷新。

### 2. 原生双内核播放体验（macOS AVPlayer / 跨平台 libmpv）
- **零 `cgo` 跨平台原生渲染层**：
  - **macOS**：默认使用系统原生 **AVPlayer**（支持杜比视界直通 / 降级 HDR10、MetalFX 硬件超分、CoreImage 色彩微调、空间音频、AirPlay 与系统画中画，并可配合 FFmpeg + `libass` 播放 MKV 与 ASS/PGS/VobSub 字幕）；可在设置中切换为 **libmpv**（`purego/objc` 挂载 `NSOpenGLView` + EDR HDR 输出）。
  - **Windows**：`user32` / `gdi32` / `opengl32` 底层 WGL 子窗口渲染（`libmpv`）。
  - **Linux**：`purego` 绑定 GTK3 `GtkOverlay` + `GtkGLArea`，兼容 X11（GLX）与 Wayland（EGL）。
- **开播前组件校验与一键部署**：支持在「设置 → 内核与画质」或开播前弹窗一键补全 `libmpv`、`FFmpeg`、`libass`、Anime4K 着色器与兜底字体（支持远端 SHA-256 校验与抗 GitHub 流控降级，也支持手动离线导入）。
- **全自制透明 Vue 3 影院播控层**：
  - **画质增强与色彩微调**：`libmpv` 支持 Anime4K（关闭/轻量/高清）、去色带 Deband、HDR（自动 HDR / 色调映射 / 关闭 + 峰值亮度 nit）、高质量缩放、补帧平滑与 ICC 校色；双核共享画面填充、旋转镜像、亮度/对比度/饱和度/伽马实时微调，以及 **`0.25x` – `8.0x`** 播放倍速。
  - **智能字幕与 AI 翻译**：支持多编码老番字幕自动转 UTF-8、在线搜字幕、一键繁转简、OpenAI 兼容接口 / macOS 端侧离线 AI 双语翻译、双语副字幕与详情页开播前选轨记忆。
  - **实用播控**：自动跳过片头/片尾、播完自动连播（含跨季）、蓝光 `.iso` 原盘与 `.strm` 直链播放、窗口置顶/迷你浮窗、播放中切换多版本、一键截图与实时渲染统计（含当前播放内核与实际 HDR 输出状态）。

### 3. 独立 60fps Canvas 弹幕系统
- 以独立 60fps Canvas 层渲染弹幕，与主/副字幕和平共存，暂停或缓冲时自动同步停走。
- 支持进度条弹幕热力图、本地同名 `.xml` 弹幕自动加载与播放中手动挂载。
- 支持配置**多个在线弹幕 API 源**（兼容弹弹Play v2 与自建 `danmaku-api`），支持独立开关、优先级排序、单源连通测试、顺序回退匹配，以及播放页内手动搜索番剧换源与时间轴偏移微调。

### 4. 现代桌面与插件生态
- **`.akpkg` 插件生态**：内置官方与网页插件商店，涵盖媒体源、刮削源、字幕源与主题换肤，支持一键安装与在线升级。
- **自动化与系统联动**：支持 **`anikino://` 自定义协议**（作品与时间点分享、直链播放、网页一键装插件及 Raycast / 快捷指令遥控）与 **Bangumi 播完自动标记已看**。
- **离线下载与隐私保护**：多线程离线下载与断点续传、隐私锁（macOS 支持触控 ID）、按媒体库精细隐藏管理。
- **跨设备同步与诊断**：WebDAV 与 iCloud Drive 支持加密云同步，支持配置 JSON 导入导出、全局代理与直连规则、脱敏诊断包一键导出与全自定义自动更新。

各版本的变更见 [GitHub Releases](https://github.com/wushuo894/ani-kino/releases)，本次发行说明见 [UPDATE.md](./UPDATE.md)。

---

## 播放页默认快捷键

所有快捷键均可在「设置 → 播放与操控 → 播放页快捷键自定义」中修改：

| 快捷键 | 说明 |
| :--- | :--- |
| `Space` | 暂停 / 继续播放 |
| `f` | 进入 / 退出全屏 |
| `Tab` | 片头 / 片尾阶段一键跳过 |
| `←` / `→` | 按自定义步长快退 / 快进（长按 `→` 触发临时倍速） |
| `↑` / `↓` / 滚轮 | 调节音量大小 |
| `m` | 静音 / 取消静音 |
| `d` | 开启 / 关闭当前视频弹幕 |
| `p` / `n` | 上一集 / 下一集 |
| `s` | 一键保存播放画面截图 |
| `,` / `.` | 逐帧后退 / 前进 |
| `l` | A-B 片段循环 |
| `[` / `]` | 字幕时间轴延迟微调 |
| `i` | 切换迷你置顶小窗 |
| `Esc` | 关闭当前浮层或退出播放 |

---

## 本地开发与构建

### 环境要求
- Go 版本见 [`go.mod`](./go.mod)（`CGO_ENABLED=0`）
- 发布工作流使用 Node.js `26` 与 `pnpm 12.23.0`
- Linux 构建/运行需安装系统依赖：`libgtk-3-dev`、`libwebkit2gtk-4.1-dev` 及 `libmpv2`（例如 `sudo apt install libmpv2` 或 `sudo pacman -S mpv`）

### 启动开发模式
```bash
pnpm install
go tool mygo dev
```

### 生成前端强类型绑定
修改 `app.go` 暴露给前端的方法签名后执行：
```bash
go tool mygo generate
```

### 运行测试与构建
```bash
# 运行 Go 测试、前端类型检查和 Node.js 测试
pnpm test

# 类型检查与前端打包
pnpm run build:web

# 构建当前平台桌面安装包
go tool mygo build
```

---

## 开源致谢

本项目基于并受益于以下优秀开源项目：
- [libmpv / mpv](https://mpv.io/)
- [Anime4K](https://github.com/bloc97/Anime4K)
- [MyGo](https://github.com/egoist/mygo)
- [purego](https://github.com/ebitengine/purego)
- [Vue 3](https://vuejs.org/) & [Naive UI](https://www.naiveui.com/)

---

## 许可协议

本项目采用 **[知识共享 署名-非商业性使用-禁止演绎 4.0 国际许可协议（CC BY-NC-ND 4.0）](https://creativecommons.org/licenses/by-nc-nd/4.0/deed.zh-hans)**，完整法律条款请参阅 [LICENSE](./LICENSE)。

使用或分发本项目时须遵守以下条件：
- **署名（BY）**：必须保留原作者署名并提供指向本仓库及本许可协议的链接。
- **禁止商用（NC）**：不得将本项目（包括源代码、构建产物及相关资源）用于任何直接或间接的商业用途或盈利行为。
- **禁止二改衍生分发（ND）**：不得对本项目进行二次修改、重新打包、转换或基于本项目制作衍生作品后对外分发。

> 如需超出上述许可范围的使用（例如商业授权或二次开发分发），请先联系作者获取书面许可。
