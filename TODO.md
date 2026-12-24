# AniKino 工作清单

> 本文档对应 [PLAN.md](./PLAN.md) 的分阶段实施清单，每完成一项及时勾选 `[x]`。

---

## Phase 0：立项与架构规划

- [x] 确定项目命名（**AniKino**）与四大播放源定位（Emby / Jellyfin / Plex / 本地刮削目录）
- [x] 锁定技术栈：`Golang + github.com/egoist/mygo + Vue 3 + Vite + Naive UI + SQLite + libmpv`
- [x] 确定核心架构与边界：独立原生 `libmpv` 播放窗、纯 `mpv` 原生 Lua OSD + ASS 弹幕、macOS 沉浸式红绿灯（与 `ani-rss-desktop` 一致）、不做托盘、按系统标准目录存储、三态主题切换
- [x] 编写完整项目规划文档 [PLAN.md](./PLAN.md)
- [x] 编写分阶段工作清单 `TODO.md`

---

## Phase 1：工程骨架、美化侧边栏与本地播放闭环

### 1.1 工程初始化与 MyGo 桌面壳
- [x] 初始化 Go 模块（`go.mod`）与 `mygo.json` 配置（含 `zh-Hans`、单实例锁、`updates` 占位配置）
- [x] 初始化前端工程（Vue 3 + Vite + TypeScript + Naive UI + `src/mygo.ts` 自动绑定）
- [x] 实现窗口初始化与平台差异处理：仅 macOS 启用 `TitleBarHidden` + `TrafficLightPosition{X: 18, Y: 18}`，不做系统托盘
- [x] 实现各系统标准用户目录初始化（配置、SQLite 数据库、缓存、日志目录）
- [x] 实现三态主题切换（深色 / 浅色 / 跟随系统）与 Naive UI 主题同步

### 1.2 SQLite 存储层与统一播放源抽象
- [x] 引入 SQLite 驱动并完成建表迁移（`media_sources`、`local_items`、`local_episodes`、`watch_history`、`favorites`、`preferences` 等）
- [x] 定义统一播放源适配器接口 `MediaSourceProvider` 与标准化数据结构（`MediaLibrary` / `MediaItem` / `PlayDetail` / `EpisodeItem` / `MediaVersion`）
- [x] 实现播放源 CRUD（新增 / 编辑 / 删除 / 排序 / 切换）与敏感凭据加密存储

### 1.3 剧场主框架与美化左侧边栏
- [x] 构建沉浸式剧场主布局（全屏背景氛围层 + 半透明可折叠左侧栏 + 顶部浮岛胶囊导航）
- [x] 左侧栏顶部适配 macOS 原生红绿灯安全区与可拖拽区域
- [x] 实现柔光玻璃胶囊选中态（去除生硬实色蓝条）与折叠/展开平滑过渡
- [x] 实现「播放源」分组区（类型徽标、快捷 `+` 添加、在线状态圆点、本地扫描状态、右键/悬停管理）

### 1.4 本地刮削目录扫描与流服务
- [x] 实现本地目录扫描器：解析 `tvshow.nfo` / `movie.nfo` / `season.nfo` / `<ep>.nfo` 及 `poster` / `fanart` / `clearlogo` / `-thumb` 入库 SQLite
- [x] 兼容本地同名多语言外挂字幕（`.ass` / `.srt` / `.sup`）识别；无 `.nfo` 的未刮削目录/文件直接跳过
- [x] 实现本地视频 HTTP Range 分片直出与本地图片/字幕文件服务

### 1.5 剧场详情页移植（源自 `ani-rss`）
- [x] 移植底部双栏 Hero 布局（全屏 `fanart` + 左下居中 `ClearLogo` + 工具按钮 + 全宽主播放按钮 + 右下元数据与「标题」简介弹窗）
- [x] 实现剧集墙横向滚动 / 网格平铺切换、选中集同步主播放按钮与下方「媒体信息」区
- [x] 实现外部播放器一键唤起（IINA / MPV / PotPlayer / Infuse / VLC / 弹弹Play / SenPlayer 等）与播放链接复制
- [x] 实现详情页 1:1 骨架屏加载态

### 1.6 `libmpv` 动态库绑定、自动下载与独立播放窗
- [x] 实现 `libmpv` 动态库运行时加载/绑定层（支持 `vo=gpu-next` + `libplacebo`、各平台硬解策略）
- [x] 实现独立原生播放窗口生命周期管理（打开、切集、关闭回调、进度回传记录到本地 SQLite）
- [x] 实现设置页 **`libmpv` 内核与着色器包（Anime4K / ArtCNN 等）一键自动下载按钮**（含进度、速率与取消）
- [x] 实现内置 **4 档画质/超分预设**（原画直出 / 轻度增强 / 动漫超分 / 影视 HDR 优化）与运行时切换
- [x] 实现音频标准配置（5.1/7.1 → 2.0 混音标准化、音量增益、可选源码直通）、高码率缓冲与解码异常兜底（报错提示 / 切软解 / 切外部播放器）

---

## Phase 2：剧场首页、检索合集与番剧进阶体验

### 2.1 剧场首页与海报墙浏览
- [x] 实现剧场首页全屏轮播 Hero Banner（剧照、ClearLogo、分级/年份/类型、简介、评分、轮播切换）
- [x] 实现首页「继续观看」进度条卡片、「我的媒体」横向分类卡片与「最近添加」模块
- [x] 实现媒体库海报墙（类型 / 年份 / 排序筛选）与系列合集（BoxSet）视图

### 2.2 检索、收藏、历史与深度详情
- [x] 实现全局搜索，支持**中文拼音首字母搜索**与**繁简通搜**
- [x] 实现详情页**多版本切换**（1080p / 4K HDR / 杜比视界 / 不同字幕组自动聚合切换）
- [x] 实现详情页底部**演职员 / 声优表**及点击反查关联作品
- [x] 实现收藏页与本地观看记录页（支持一键续播、删除与清空）

### 2.3 番剧专属与播放窗原生体验
- [x] 集成定制 `mpv` Lua 扩展脚本（`F1~F4` 实时切换 4 档超分预设、`z`/`x` 字幕偏移、原生 OSD 提示）
- [x] 支持实时播放统计浮层（`i` 键呼出 Stats：硬解状态、生效着色器、HDR/DV 色彩空间、码率、丢帧）
- [x] 实现自动跳过 OP / ED（识别本地 MKV 章节 `OP`/`Opening`/`片头`/`ED`/`Ending`/`片尾`，预留远端 Intro Skipper / Markers 接入点）
- [x] 实现全局音轨/字幕偏好记忆、外挂字幕自动加载、字幕时间轴微调（`z` / `x` ±0.1s）及开源思源黑体缺字兜底自动下载
- [x] 实现**弹幕系统**：支持本地 `.xml` 弹幕转动态防重叠 ASS 层交给 `libass` 原生渲染（支持开关、不透明度与字号调节）
- [x] 实现单集播完自动连播（可开关）与季末自动衔接下一季
- [x] 完善标准快捷键体系与设置页快捷键速查

---

## Phase 3：Emby / Jellyfin 播放源与图片缓存

### 3.1 Emby & Jellyfin 适配器
- [x] 实现 Emby / Jellyfin 共享网络层：支持多账号切换、自签名 HTTPS 证书放行、HTTP/SOCKS5 代理
- [x] 实现 Emby 播放源适配（账号密码 / API Key 认证、连接测试、媒体库、海报墙、详情、多版本、直链流、演职员）
- [x] 实现 Jellyfin 播放源适配（复用共享底座并处理认证头与接口差异）

### 3.2 远端图片本地缓存
- [x] 实现 Go 后端本地磁盘图片缓存与缩略图尺寸请求代理
- [x] 提供设置页缓存占用统计与一键清理图片缓存功能

---

## Phase 4：Plex 播放源、诊断备份与发布打磨

### 4.1 Plex 播放源接入
- [ ] 实现 Plex Token / PIN 授权登录与多服务器切换
- [ ] 实现 Plex 媒体库、详情聚合、多版本、合集、演职员与 Markers（跳过片头/片尾）支持

### 4.2 配置备份、日志与诊断
- [ ] 实现播放源配置、画质预设、本地收藏的一键导入 / 导出
- [ ] 统一采集 Go 后端与 `libmpv` 运行日志，设置页提供「打开日志目录」与「一键导出诊断包」

### 4.3 自动更新与跨平台发布
- [ ] 接入 `github.com/egoist/mygo/plugins/updater` 自动更新与 GitHub Releases 发行配置（参照 `ani-rss-desktop`）
- [ ] 完成 macOS（Apple Silicon / Intel）与 Windows 端到端构建、HDR/DV/超分/弹幕实测与细节打磨
