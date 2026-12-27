### 修复与优化
- **macOS `libmpv` 动态库加载失败修复**：改为纯 Go 直接修补 Mach-O `LC_RPATH`（写入 `@loader_path`），不再依赖 Xcode Command Line Tools 的 `install_name_tool`，彻底解决纯净 macOS 环境下加载 `libmpv.dylib` 报 `Library not loaded: @rpath/libass.dylib` 的问题；已下载过内核的用户升级后会自动原地修复并重签名，无需重新下载。
- **播放器双击全屏冲突修复**：引入单击延迟判别窗口，修复播放画面双击切换全屏时触发单击暂停的问题。
- **内核设置页显示优化**：移除「内核与画质」顶部卡片中与下方进度条重复的下载进度文案。
