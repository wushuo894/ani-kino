### 修复
- **macOS `libmpv` 动态库加载失败修复**：改为纯 Go 直接修补 Mach-O `LC_RPATH`（写入 `@loader_path`），不再依赖 Xcode Command Line Tools 的 `install_name_tool`，彻底解决纯净 macOS 环境下加载 `libmpv.dylib` 报 `Library not loaded: @rpath/libass.dylib` 的问题。
- **已下载内核自动自愈**：加载失败时自动原地修补同目录 `.dylib` 并重签名重试，此前已下载过内核的用户升级后无需重新下载。
