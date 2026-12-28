<p align="center">
  <img src="./resources/icon.png" alt="AniKino" width="112" height="112" />
</p>

<h1 align="center">AniKino</h1>

<p align="center">
  面向动漫与影视爱好者的多源影院级桌面媒体库与播放器<br/>
  基于 <strong>Go + MyGo (零 cgo) + Vue 3 + libmpv</strong> 构建，原生支持 macOS / Windows / Linux
</p>

<p align="center">
  <a href="https://ani-kino.wushuo.top"><img src="https://img.shields.io/badge/Website-ani--kino.wushuo.top-4f46e5" alt="Website" /></a>
  <a href="https://github.com/wushuo894/ani-kino/releases"><img src="https://img.shields.io/github/v/release/wushuo894/ani-kino?color=4f46e5&label=Release" alt="Release" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-CC%20BY--NC--ND%204.0-4f46e5" alt="License: CC BY-NC-ND 4.0" /></a>
  <img src="https://img.shields.io/badge/Platform-macOS%20%7C%20Windows%20%7C%20Linux-6366f1" alt="Platform" />
</p>

---

## 核心特性

### 1. 统一多源媒体库
- **Emby / Jellyfin**：支持账号密码与 API Key 认证、自签名 HTTPS 放行、HTTP/SOCKS5 代理、服务端全库搜索、收藏与已看/未看状态同步、外挂/内封字幕及多版本切换。
- **Plex**：支持手动 `X-Plex-Token` 和网页 PIN 授权后选择服务器，支持电影/剧集库、继续观看、多版本、外挂字幕、演职员表与已看同步。
- **ANI-RSS 与播放源插件**：内置 ANI-RSS 播放源，可在「设置 → 插件与商店」安装飞牛影视、极空间、IPTV、夸克网盘等播放源插件。
- **本地刮削目录**：支持多目录按文件夹自动拆分为独立媒体库（仿 Emby 媒体库体验），自动解析 `tvshow.nfo` / `movie.nfo` / 单集 `.nfo`、海报剧照与同名外挂字幕及 `.xml` 弹幕，未刮削文件自动跳过。
- **跨源合并与切换**：继续观看、搜索、收藏和观看记录可合并同一作品。详情页发现其他播放源也有该作品时，可直接切换。默认开启跨源合并，可在「设置 → 外观与首页」关闭。
- **大媒体库浏览**：按滚动位置分页加载，支持海报、缩略图、徽标和横幅视图。图片样式与标题首字母跳转随播放源能力提供，文件夹支持网格和列表。
- **首页持久化缓存与本地图片代理**：远端海报与剧照自动写入磁盘缓存，再次启动时优先显示缓存内容，并在后台刷新。

### 2. 单窗口同进程真内嵌 `libmpv` 播放体验
- **零 `cgo` 跨平台原生渲染层**：
  - **macOS**：`purego/objc` 挂载底层 `NSOpenGLView`（独立渲染线程 + 全屏过渡防争锁）。
  - **Windows**：`user32` / `gdi32` / `opengl32` 底层 WGL 子窗口渲染。
  - **Linux**：`purego` 绑定 GTK3 `GtkOverlay` + `GtkGLArea`，兼容 X11（GLX）与 Wayland（EGL）。
- **内置运行资源一键部署**：macOS / Windows 支持在「设置 → 内核与画质」一键下载并配置独立 `libmpv` 动态库、Anime4K v4 着色器包与思源黑体兜底字体（支持随时清理删除）；Linux 自动探测系统 `libmpv.so.2`。
- **全自制透明 Vue 3 影院播控层**：
  - 5 项独立画质与解码开关（Anime4K `关闭/轻量/高清`、去色带 Deband、HDR 动态色调映射、高质量缩放、硬件解码 3 档），支持播放中实时热切换。
  - 补帧平滑（Interpolation）、ICC 广色域自动校色、画面填充模式（原比例/裁剪铺满/拉伸）、亮度/对比度/饱和度/伽马实时微调。
  - 智能三级字幕选轨、双语副字幕、字幕字号/位置/ASS 样式覆盖/黑边显示、临时加载本地字幕。
  - 自动跳过片头/片尾（兼容 Plex Markers、Jellyfin MediaSegments / Intro Skipper 与本地 MKV 章节）、播完自动连播（含跨季）、窗口置顶、播放中切换多版本与一键截图。

### 3. 独立副字幕轨弹幕系统
- 以 `secondary-sid` 副字幕轨原生渲染，与主字幕和平共存、互不抢轨。
- 支持本地同名 `.xml` 弹幕自动加载与播放中手动挂载。
- 支持配置**多个在线弹幕 API 源**（兼容弹弹Play v2 与自建 `danmaku-api`），支持独立开关、优先级排序、单源连通测试、顺序回退匹配，以及播放页内手动搜索番剧换源与时间轴偏移微调。

### 4. 现代桌面细节
- 三态外观主题（深色 / 浅色 / 跟随系统）、全站靛蓝主色与毛玻璃视觉、无动画居中弹窗、自定义右键菜单。
- 配置一键导入/导出（JSON）、本地滚动文件日志与脱敏诊断包一键导出（`.zip`）。
- WebDAV 与 iCloud Drive 可同步播放源、收藏、观看历史和设置，支持设置自动拉取频率及允许后台同步。
- 基于 `mygo.Updater` 的全自定义更新弹窗，支持静默检查、更新日志展示、进度下载与一键重启生效。
- 已安装插件有兼容更新时，首页顶栏显示更新数量，点击可打开「插件与商店」。

各版本的变更见 [GitHub Releases](https://github.com/wushuo894/ani-kino/releases)，本次发行说明见 [UPDATE.md](./UPDATE.md)。

---

## 播放页快捷键

| 快捷键 | 说明 |
| :--- | :--- |
| `Space` | 暂停 / 继续播放 |
| `f` | 进入 / 退出全屏 |
| `Tab` | 片头 / 片尾阶段一键跳过 |
| `←` / `→` | 按自定义步长快退 / 快进（长按 `→` 触发临时倍速） |
| `↑` / `↓` / 滚轮 | 调节音量大小 |
| `m` | 静音 / 取消静音 |
| `d` | 开启 / 关闭当前视频弹幕 |
| `s` | 一键保存播放画面截图 |
| `z` / `x` | 字幕时间轴延迟微调（±0.1s） |
| `i` | 呼出 / 关闭实时渲染统计浮层 |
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
