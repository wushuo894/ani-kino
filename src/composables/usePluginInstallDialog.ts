import { reactive } from 'vue'
import type { PluginPackagePreview } from '../mygo'

interface PluginInstallDialogState {
  show: boolean
  preview: PluginPackagePreview | null
}

let pendingResolver: ((confirmed: boolean) => void) | null = null

export const pluginInstallDialogState = reactive<PluginInstallDialogState>({
  show: false,
  preview: null,
})

/** 弹出美化版「本地插件包安装确认」弹窗，返回用户是否确认安装。 */
export function confirmLocalPluginInstall(preview: PluginPackagePreview): Promise<boolean> {
  if (pendingResolver) {
    pendingResolver(false)
    pendingResolver = null
  }
  pluginInstallDialogState.preview = preview
  pluginInstallDialogState.show = true
  return new Promise<boolean>((resolve) => {
    pendingResolver = resolve
  })
}

export function resolvePluginInstallDialog(confirmed: boolean) {
  pluginInstallDialogState.show = false
  const resolver = pendingResolver
  pendingResolver = null
  if (resolver) resolver(confirmed)
}
