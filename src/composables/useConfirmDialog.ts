import { reactive } from 'vue'

export type ConfirmTone = 'info' | 'warning' | 'danger'
export type ConfirmResult = 'confirm' | 'secondary' | 'cancel'

export interface ConfirmDialogOptions {
  title: string
  content: string
  tone?: ConfirmTone
  confirmText?: string
  cancelText?: string
  /** 可选第三按钮（如「仅删记录」与「连同文件删除」并列） */
  secondaryText?: string
  secondaryTone?: 'default' | 'danger'
}

interface ConfirmDialogState {
  show: boolean
  title: string
  content: string
  tone: ConfirmTone
  confirmText: string
  cancelText: string
  secondaryText: string
  secondaryTone: 'default' | 'danger'
}

export const confirmDialogState = reactive<ConfirmDialogState>({
  show: false,
  title: '',
  content: '',
  tone: 'info',
  confirmText: '确认',
  cancelText: '取消',
  secondaryText: '',
  secondaryTone: 'default',
})

let currentResolver: ((result: ConfirmResult) => void) | null = null

/** 内部调用：结束当前确认弹窗并返回用户选择结果。 */
export function resolveConfirmDialog(result: ConfirmResult) {
  confirmDialogState.show = false
  const resolver = currentResolver
  currentResolver = null
  if (resolver) {
    resolver(result)
  }
}

/** 唤起全局统一毛玻璃确认弹窗，返回 'confirm' | 'secondary' | 'cancel'。 */
export function confirmDialog(options: ConfirmDialogOptions): Promise<ConfirmResult> {
  if (currentResolver) {
    currentResolver('cancel')
    currentResolver = null
  }
  confirmDialogState.title = options.title
  confirmDialogState.content = options.content
  confirmDialogState.tone = options.tone || 'info'
  confirmDialogState.confirmText = options.confirmText || '确认'
  confirmDialogState.cancelText = options.cancelText || '取消'
  confirmDialogState.secondaryText = options.secondaryText || ''
  confirmDialogState.secondaryTone = options.secondaryTone || 'default'
  confirmDialogState.show = true

  return new Promise<ConfirmResult>((resolve) => {
    currentResolver = resolve
  })
}

/** 两按钮快捷封装：用户点击主确认按钮时返回 true。 */
export async function confirmAction(options: ConfirmDialogOptions): Promise<boolean> {
  const res = await confirmDialog(options)
  return res === 'confirm'
}
