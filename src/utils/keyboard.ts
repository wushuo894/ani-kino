/** Safari 确认候选词时部分按键只提供 229，用它兼容 isComposing 不可用的事件。 */
export function isComposingKey(event: KeyboardEvent): boolean {
  return event.isComposing || event.keyCode === 229
}
