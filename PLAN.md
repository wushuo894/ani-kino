# AniKino 项目规划

> **AniKino**（*Ani* = Anime，*Kino* = 德语/俄语「电影院」）是一款面向番剧与影视爱好者的沉浸式多源媒体库播放器，统一聚合 **Emby / Jellyfin / Plex / 本地刮削目录**，提供影院级剧场视觉与流畅的观影体验。

---

## 1. 核心定位与功能范围

### 1.1 四大播放源（统一称「播放源」）
不再使用传统「服务器」命名，统一抽象为 **播放源（Media Source）**：

| 播放源类型 | 接入方式 | 元数据与图片 | 播放流 |
| :--- | :--- | :--- | :--- |
| **Emby** | Emby REST API（支持账号密码 / API Key 登录） | 实时拉取 + 本地缓存 | 直链 / 代理流 |
| **Jellyfin** | Jellyfin REST API（与 Emby 协议高度同源，共用适配底座） | 实时拉取 + 本地缓存 | 直链 / 代理流 |
| **Plex** | Plex API（Token / PIN 授权） | 实时拉取 + 本地缓存 | 直链 / 代理流 |
| **本地目录** | 直接读取本地磁盘目录与刮削文件 | 解析 `tvshow.nfo` / `movie.nfo` / `season.nfo` / `<ep>.nfo` 及 `poster` / `fanart` / `clearlogo` / `-thumb`，**扫描后持久化写入 SQLite** | 本地文件 HTTP Range 直出 |

### 1.2 核心页面与能力
- **剧场首页**：全屏沉浸式轮播 Hero Banner（背景剧照、居中/左下 ClearLogo、年份/分级/类型、简介、评分）+ 顶部浮岛胶囊切换（媒体 / 搜索 / 收藏）+ 下方「我的媒体」横向分类卡片 + 「继续观看」/「最近添加」。
- **媒体库浏览页**：海报墙网格视图、筛选（类型 / 年份 / 状态 / 排序）、实时搜索。
- **剧场详情页（直接移植自 `ani-rss`）**：
  - 复用已打磨成熟的沉浸式底部双栏 Hero（全屏 `fanart` 剧照 + 左下居中 ClearLogo + 工具按钮 + 全宽主播放按钮 + 右下季标/类型/简介弹窗/首播日期/时长/集数）；
  - 下方剧集墙支持**横向滚动 / 网格平铺**切换，并支持**多版本切换**与**演职员/声优表**（点击反查同声优/演职员关联作品）；
  - 点击剧集选中并同步主播放按钮与下方**选中集媒体信息区**；点击播放按钮**弹出独立原生 `libmpv` 播放窗口**（保证 HDR / 杜比视界直通最稳、零透明合成器干扰）；
  - 同时支持**一键唤起外部播放器**（IINA / MPV / PotPlayer / Infuse / VLC / 弹弹Play / SenPlayer 等）与复制播放链接。
- **媒体库浏览、检索与合集**：
  - 首页聚合**「继续观看」进度条卡片**、**「我的媒体」横向分类卡片**、**「最近添加」**与**系列合集（BoxSet）**；
  - 支持**中文拼音首字母搜索**（如 `zsdzz` 命中《转生大作战》）与**繁简通搜**。
- **播放记录与收藏**：记录本地观看进度、上次观看集数与收藏列表（存储于 SQLite）。
- **播放源管理与设置**：新增/编辑/测试/切换播放源（支持同一服务器多账号切换、自签名 HTTPS 证书放行、HTTP/SOCKS5 代理、凭据加密存储），本地目录扫描与进度展示、外观与播放器偏好设置，支持**配置与收藏一键导入/导出**、**日志与一键诊断包导出**。

### 1.3 番剧、画质与交互能力（已确认）
- **画质与超分预设（内置 4 档）**：
  1. `原画直出`（最低功耗、无额外着色器）
  2. `轻度增强`（去色带 `deband` + 自适应锐化）
  3. `动漫超分`（Anime4K / ArtCNN 着色器管线）
  4. `影视 HDR 优化`（HDR10 / HLG / 杜比视界 `libplacebo` 色彩与动态色调映射优化）
  - 播放中支持快捷键 / OSD 实时切换；设置页提供 **`libmpv` 内核与着色器包一键自动下载按钮**。
- **实时播放统计面板（Stats）**：支持快捷键呼出浮层，展示硬解状态、生效着色器、HDR/DV 色彩空间、码率与丢帧率。
- **自动跳过 OP / ED**：支持读取 Emby / Jellyfin（Intro Skipper）、Plex（Markers）及本地 MKV 章节（`Chapters`），自动或弹窗跳过片头片尾。
- **音轨与字幕智能记忆与微调**：全局 + 单剧级偏好记忆（优先匹配日语音轨与简中/双语 ASS 字幕），自动加载本地同名多语言外挂字幕（`.ass` / `.srt` / `.sup`）；支持字幕时间轴偏移微调（`z` / `x` ±0.1s）、字号与位置微调，缺失字体时提供开源思源黑体兜底。
- **自动连播**：单集播完自动衔接下一集（可开关），季末自动衔接下一季。
- **多版本切换**：同一集存在多版本（1080p / 4K HDR / 杜比视界 / 不同字幕组）时，详情页支持快速切换版本。
- **弹幕支持**：支持接入弹弹Play 接口与本地 XML 弹幕，转为动态 ASS 层交给 `libass` 原生渲染，支持开关与样式调节。
- **本地图片缓存**：Go 后端对远端 Emby / Jellyfin / Plex 海报、剧照与 Logo 做本地磁盘缓存与缩略图尺寸请求，保障海报墙滑动流畅。
- **音频、缓冲与异常兜底（标准配置）**：
  - 多声道混音标准化（5.1/7.1 → 2.0 防止人声过小）、音量增益（最高 150%~200%）及可选源码直通（AC3 / EAC3 / TrueHD / DTS）；
  - 高码率/4K 原盘合理配置 `demuxer` 内存缓冲，保障拖拽顺滑；
  - 单集播放/解码异常时展示明确错误原因，支持一键切换软解或外部播放器兜底。
- **标准交互与系统集成**：标准播放器快捷键体系（空格/方向键/上下集/倍速/截图/切预设/字幕偏移/全屏）+ 系统媒体键集成（macOS Now Playing / Windows SMTC）；**不做系统托盘**，遵循各系统原生窗口关闭习惯（Windows/Linux 点关闭直接退出，macOS 点红灯关闭窗口保留 Dock、`Cmd+Q` 退出）。
- **主题外观**：支持 **深色 / 浅色 / 跟随系统** 三态主题切换。
- **应用分发、日志与自动更新（参照 `ani-rss-desktop`）**：
  - **数据存储路径**：遵循各操作系统标准用户目录保存配置、SQLite 数据库与缓存（`os.UserConfigDir()` / `os.UserCacheDir()`）；
  - **日志与诊断**：统一采集 Go 后端与 `libmpv` 运行日志，提供一键打开日志目录与导出诊断包；
  - **应用自动更新**：接入 MyGo 官方 `updater` 插件（`github.com/egoist/mygo/plugins/updater` + `mygo.json` 的 `updates` 配置），支持 GitHub Releases 自动检查、弹窗提示与静默安装重启。

### 1.4 暂不纳入范围（当前边界）
- **本地增量扫描与文件监听**：暂不做 `fsnotify` 实时监听与复杂增量对比，前期仅考虑本地磁盘常规扫描。
- **本地目录多分类映射与无 NFO 兜底**：本地播放源不做按目录划分媒体分类，遇到无 `.nfo` 的未刮削目录/文件直接跳过不入库。
- **网盘 / 挂载盘专项防风控优化**：当前只面向本地磁盘场景。
- **便携模式（Portable）**：不做绿色便携目录模式，统一按各操作系统标准目录保存。
- **系统托盘**：不做后台驻留托盘图标。
- **远端播放进度双向回写与离线补报队列**：暂不考虑将本地进度回写远端服务器或维护离线补报队列。

---

## 2. 技术栈规划

- **桌面应用框架与后端**：**Golang** + **`github.com/egoist/mygo`**（与 `ani-rss-desktop` 同源架构）
  - 使用 `mygo.Bind(...)` 自动生成前端 TypeScript 绑定（`src/mygo.ts`），接入单实例锁、简体中文文案（`zh-Hans`）与官方 `updater` 自动更新插件；
  - 统一播放源适配器接口（`MediaSourceProvider`）：屏蔽 Emby / Jellyfin / Plex / Local 差异，向前端输出标准化的 `MediaLibrary`、`MediaItem`、`PlayDetail`、`EpisodeItem`。
  - **SQLite**（推荐纯 Go `modernc.org/sqlite` 或 `mattn/go-sqlite3`）：按系统标准应用数据目录存放，存储播放源配置、本地媒体库扫描索引、观看历史、收藏与设置。
  - 本地文件与图片缓存服务：支持本地视频 `HTTP Range` 分片直出，以及远端图片磁盘缓存与缩略图代理。
- **前端**：**Vue 3 + Vite + Naive UI**
  - 组件库：**Naive UI**（用于设置页、播放源配置表单、弹窗、下拉菜单、通知提示等）；
  - 剧场视觉区（首页轮播、海报墙、详情页 Hero、剧集墙、左侧导航栏）：自定义精细 CSS，无缝移植 `ani-rss` 已打磨好的 `PlayDetailView.vue` 布局与交互。
- **视频播放内核（主力：`libmpv` + `vo=gpu-next` / `libplacebo`，独立原生播放窗口）**：
  - **内核集成与窗口形态**：直接绑定 `libmpv` 动态库（结合运行时动态加载 / CGO 方案以兼容设置页一键自动下载 `libmpv`），点击播放时弹出独立原生播放窗口（类似 IINA / Infuse），避开透明 WebView 叠加对 HDR/DV 直通的合成器干扰，画质、帧率与稳定性最优。
  - **OSD 与弹幕渲染（纯 `mpv` 原生管线）**：播放窗口内采用定制 Lua OSD 皮肤（类似 `uosc` / `modernz` 风格）承载进度条、选集、4 档超分切换与跳过 OP 交互；弹幕实时转为动态 ASS 字幕层交给 `libass` 渲染，全屏 HDR / 杜比视界零干扰。
  - **超分与画质增强**：基于 mpv GLSL 着色器管线（`glsl-shaders`），内置 **4 档一键切换画质预设**（原画直出 / 轻度增强 / 动漫超分 Anime4K / 影视 HDR 优化），Windows 下支持对接 NVIDIA RTX VSR 等硬件超分；设置页提供 **内核与着色器包自动下载按钮**。
  - **HDR（HDR10 / HLG / HDR10+）**：借助 `libplacebo`（Vulkan / Metal / D3D11）在 HDR 显示器实现原生直通，在 SDR 屏幕上执行高质量动态色调映射（`spline` / `bt.2446a` / `st2094-40`）。
  - **杜比视界（Dolby Vision）**：原生支持 **DV Profile 5 / 7（基础层）/ 8** 实时解码与色彩空间映射，避免偏绿/偏紫问题。
  - **字幕与格式**：原生内置 **libass**（完整 ASS 特效、双语与内嵌字体），兼容本地外挂字幕自动加载，全格式直解（MKV / HEVC / AV1 / TrueHD / FLAC 等）。
  - **统计与扩展**：内置实时播放统计面板（Stats）、MKV 章节跳过 OP/ED 与弹幕叠加层，并保留全套外部播放器协议唤起与直链复制。

---

## 3. 界面与视觉美化方案（重点：左侧边栏重构）

参考图右侧的沉浸式大剧照与「我的媒体」卡片质感很好，但原图左侧边栏存在**底色生硬割裂、高亮项纯蓝实色条过于刺眼、分组层级单薄**的问题。**AniKino** 左侧边栏按以下方向重构：

1. **半透明融入剧场背景**：
   - 取消厚重死板的纯黑/纯灰实底，采用低饱和半透明底色 + 细腻右侧微光分割线（`1px` 低透明边框），让右侧全屏剧照的氛围色自然透出到侧栏边缘，整体连成一块画布。
2. **克制高级的选中态**：
   - 弃用生硬的大面积纯蓝实色块，改为**柔光玻璃胶囊**（浅半透明渐变底 + `1px` 内高光描边 + 左侧 3px 呼吸感主题色指示竖条），悬停平滑过渡。
3. **清晰的信息分区（上导航 / 中播放源 / 下状态与设置）**：
   - **macOS 标题栏与红绿灯处理（与 `ani-rss-desktop` 一致）**：
     - 仅 macOS（`runtime.GOOS == "darwin"`）启用沉浸式标题栏：`TitleBarStyle = mygo.TitleBarHidden`，并设置 `TrafficLightPosition = &mygo.Point{X: 18, Y: 18}`；
     - 页面内容延伸至标题栏下方，侧边栏顶部预留原生红绿灯安全区（工具栏与品牌/折叠按钮按红绿灯底边向下排布，顶部留出可拖拽区域）；Windows / Linux 保持系统完整窗口装饰。
   - **顶部**：品牌标识（`AniKino`）+ 一键折叠侧栏按钮（支持窄图标模式与展开模式平滑切换）。
   - **主导航区**：首页 / 媒体库 / 收藏 / 观看记录 / 搜索（简洁线性图标 + 留白呼吸感）。
   - **「播放源」分组区**（替代原「服务器」）：
     - 分组标题旁提供快捷 `+` 添加按钮；
     - 每个播放源条目以轻量卡片行呈现：专属类型徽标（Emby / Jellyfin / Plex / 本地）+ 名称 + 极细在线状态圆点（绿/灰）+ 悬停切换/右键管理；
     - 本地播放源扫描中直接展示微缩旋转进度或扫描状态。
   - **底部固定区**：设置入口 + 主题切换（深色 / 浅色 / 跟随系统）。
4. **顶部浮岛胶囊栏**：
   - 保留参考图顶部居中悬浮毛玻璃胶囊（如「媒体 / 搜索 / 收藏」或当前媒体库快速切换）与右上角刷新/播放源状态快捷操作。

---

## 4. SQLite 核心数据模型（草案）

```sql
-- 播放源配置（emby / jellyfin / plex / local）
media_sources (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  type TEXT NOT NULL,          -- emby | jellyfin | plex | local
  url TEXT,                    -- 远端地址（local 为空）
  auth_json TEXT,              -- 加密/序列化凭据（token / api_key / user_id）
  local_paths_json TEXT,       -- 本地目录列表（仅 local 使用）
  sort_order INTEGER DEFAULT 0,
  created_at INTEGER,
  updated_at INTEGER
)

-- 本地扫描媒体库条目（番剧 / 电影主记录）
local_items (
  id TEXT PRIMARY KEY,
  source_id TEXT NOT NULL,
  media_type TEXT NOT NULL,    -- series | movie
  title TEXT NOT NULL,
  original_title TEXT,
  plot TEXT,
  rating REAL DEFAULT 0,
  year INTEGER DEFAULT 0,
  premiered TEXT,
  runtime INTEGER DEFAULT 0,
  genres_json TEXT,
  dir_path TEXT NOT NULL,
  poster_path TEXT,
  backdrop_path TEXT,
  logo_path TEXT,
  total_episodes INTEGER DEFAULT 0,
  updated_at INTEGER
)

-- 本地扫描单集记录
local_episodes (
  id TEXT PRIMARY KEY,
  item_id TEXT NOT NULL,
  season INTEGER DEFAULT 1,
  season_title TEXT,
  episode REAL DEFAULT 1,
  episode_title TEXT,
  overview TEXT,
  aired TEXT,
  runtime TEXT,
  file_path TEXT NOT NULL UNIQUE,
  file_name TEXT NOT NULL,
  ext_name TEXT,
  file_size INTEGER DEFAULT 0,
  thumb_path TEXT,
  last_modify INTEGER DEFAULT 0
)

-- 播放进度与观看历史
watch_history (
  id TEXT PRIMARY KEY,
  source_id TEXT NOT NULL,
  item_id TEXT NOT NULL,
  episode_id TEXT,
  position_sec REAL DEFAULT 0,
  duration_sec REAL DEFAULT 0,
  completed INTEGER DEFAULT 0,
  updated_at INTEGER
)

-- 收藏记录
favorites (
  id TEXT PRIMARY KEY,
  source_id TEXT NOT NULL,
  item_id TEXT NOT NULL,
  created_at INTEGER
)
```

---

## 5. 建议目录结构

```text
ani-kino/
├── PLAN.md                      # 项目规划文档（本文件）
├── cmd/                         # Go 主程序入口
├── internal/
│   ├── api/                     # HTTP / RPC 路由与控制器
│   ├── source/                  # 统一播放源适配器
│   │   ├── provider.go          # 统一接口定义
│   │   ├── emby/                # Emby 适配器
│   │   ├── jellyfin/            # Jellyfin 适配器
│   │   ├── plex/                # Plex 适配器
│   │   └── local/               # 本地刮削 NFO/图片扫描器
│   ├── store/                   # SQLite 初始化、迁移与 DAO
│   ├── player/                  # libmpv 封装 / mpv IPC 控制与超分着色器预设管理
│   └── stream/                  # 本地视频/图片 Range 代理与直出
└── web/                         # Vue 3 + Vite + Naive UI 前端
    └── src/
        ├── layout/              # 剧场主框架与美化后的可折叠左侧栏
        ├── views/
        │   ├── HomeView.vue     # 全屏轮播 Hero + 「我的媒体」首页
        │   ├── LibraryView.vue  # 媒体库海报墙与筛选
        │   ├── DetailView.vue   # 移植自 ani-rss 的剧场详情页
        │   ├── SourcesView.vue  # 播放源管理页
        │   └── SettingsView.vue # 设置页
        └── components/          # 播放器舞台、媒体卡片、简介弹窗等
```

---

## 6. 分阶段实施路线

- **Phase 1：工程骨架与本地播放源闭环**
  - 初始化 Go 后端 + SQLite 存储层 + Vue 3 / Naive UI 前端骨架；
  - 实现美化后的可折叠左侧栏（含「播放源」列表）与剧场主框架；
  - 实现本地目录扫描器（解析 NFO + 本地图片 + 外挂字幕入库 SQLite）与本地视频/图片流接口；
  - 移植 `ani-rss` 的剧场详情页与播放舞台，接入 `libmpv`（含自动下载按钮、4 档画质预设、实时 Stats 面板、音字幕偏好记忆），跑通本地看番全流程。
- **Phase 2：剧场首页、媒体库与番剧进阶体验**
  - 完成全屏轮播 Hero Banner、顶部浮岛胶囊导航、「我的媒体」横向卡片、海报墙、全局搜索、收藏与本地观看历史；
  - 实现自动跳过 OP / ED、多版本切换、弹幕支持（弹弹Play + 本地 XML）、标准快捷键与系统媒体键（Now Playing / SMTC）。
- **Phase 3：Emby / Jellyfin 播放源接入**
  - 接入 Emby & Jellyfin 认证（多账号、自签名 HTTPS 放行、代理与凭据加密）、媒体库列表、详情聚合、视频直链播放与本地图片磁盘缓存。
- **Phase 4：Plex 播放源与完善收尾**
  - 接入 Plex 认证与媒体库（含 Markers 跳过片头）；
  - 完成配置与收藏一键导入/导出、性能缓存调优与多端细节打磨。

---

## 7. 规划状态

核心架构、技术栈（`Golang + github.com/egoist/mygo + Vue 3 + Naive UI + SQLite + libmpv 动态库绑定`）、窗口形态（独立原生播放窗口 + 纯 `mpv` 原生 Lua OSD/ASS 弹幕管线 + macOS 沉浸式红绿灯 + 无托盘）、三态主题、功能范围与边界均已全部确认，随时可按 **Phase 1** 启动项目初始化与编码。
