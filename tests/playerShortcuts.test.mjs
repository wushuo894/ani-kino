import test from 'node:test'
import assert from 'node:assert/strict'
import { computed, effectScope, nextTick, ref } from 'vue'
import defaults from '../internal/model/default_keybindings.json' with { type: 'json' }
import { formatKeyCode, playerShortcutCode, usePlayerBindings, usePlayerShortcuts } from '../src/composables/player/usePlayerShortcuts.ts'

// 设置页读取编辑中的配置，播放页先用默认值，等异步读取配置后再更新提示。
test('键帽和悬停提示共用组合键格式，缺少绑定时不追加说明', () => {
  const keys = ref()
  const settings = usePlayerBindings(() => keys.value, () => defaults)
  const player = usePlayerBindings(keys, defaults)
  const pause = computed(() => '暂停' + player.shortcutHint('togglePause'))
  const danmaku = computed(() => '点击管理' + player.shortcutHint('toggleDanmaku', '快速开关'))
  assert.equal(pause.value, '暂停 (Space)')
  assert.equal(danmaku.value, '点击管理 (D 快速开关)')
  assert.equal(player.shortcutHint('unbound', '快速开关'), '')

  keys.value = {
    togglePause: 'Ctrl+KeyK', seekBack: 'Alt+ArrowLeft', seekForward: 'Alt+ArrowRight',
    toggleFull: 'Shift+Digit1', screenshot: 'Meta+KeyP', toggleDanmaku: 'Ctrl+Shift+KeyD',
    abLoop: 'BracketLeft', toggleMini: 'KeyV',
  }
  assert.equal(pause.value, '暂停 (Ctrl + K)')
  assert.equal(danmaku.value, '点击管理 (Ctrl + Shift + D 快速开关)')
  for (const [action, label] of Object.entries({
    togglePause: 'Ctrl + K', seekBack: 'Alt + ←', seekForward: 'Alt + →', toggleFull: 'Shift + 1',
    screenshot: 'Meta + P', toggleDanmaku: 'Ctrl + Shift + D', abLoop: '[', toggleMini: 'V',
  })) {
    assert.equal(formatKeyCode(settings.binding(action)), label)
    assert.equal(player.shortcutHint(action), ` (${label})`)
  }
  keys.value.togglePause = ''
  assert.equal(pause.value, '暂停 (Space)')
  keys.value = { ...defaults }
  assert.equal(danmaku.value, '点击管理 (D 快速开关)')
})

// 录入时等待主键，保证设置页生成的组合键和播放页匹配时的修饰键顺序一致。
test('单独按修饰键不会完成快捷键录入', () => {
  for (const code of ['ControlLeft', 'ShiftRight', 'AltLeft', 'MetaRight']) {
    assert.equal(playerShortcutCode({ code }), '')
  }
  assert.equal(playerShortcutCode({ code: 'KeyK', ctrlKey: true }), 'Ctrl+KeyK')
  assert.equal(playerShortcutCode({ code: 'KeyK', shiftKey: true, altKey: true }), 'Alt+Shift+KeyK')
})

// 通过同一个模拟窗口分派按键，测试结束后释放监听器和 DOM 占位对象。
function setupShortcutWindow(t) {
  const target = new EventTarget()
  const scope = effectScope()
  globalThis.window = target
  globalThis.HTMLInputElement = class extends EventTarget {}
  globalThis.HTMLTextAreaElement = class extends EventTarget {}
  t.after(() => {
    scope.stop()
    delete globalThis.window
    delete globalThis.HTMLInputElement
    delete globalThis.HTMLTextAreaElement
  })
  return { target, scope }
}

// 交换组合键后，已注册的键盘监听器和提示都应读取新绑定，重置时一起恢复。
test('交换快捷键和恢复默认后提示与实际动作一致', async (t) => {
  const { target, scope } = setupShortcutWindow(t)
  const keybindings = ref({ togglePause: 'Ctrl+KeyK' })
  const { shortcutHint } = usePlayerBindings(keybindings, defaults)
  const actions = []
  scope.run(() => usePlayerShortcuts({
    state: ref({ chapters: [] }),
    defaultKeys: defaults,
    keybindings,
    onTogglePause: () => actions.push('pause'),
    onToggleFullscreen: () => actions.push('full'),
  }))
  await nextTick()

  // 同一组按键依次经过原绑定、交换后的绑定和默认绑定。
  function press(code, ctrlKey = false) {
    target.dispatchEvent(Object.assign(new Event('keydown', { cancelable: true }), { code, ctrlKey }))
  }
  press('KeyK', true)
  assert.equal(shortcutHint('togglePause'), ' (Ctrl + K)')
  keybindings.value = { togglePause: defaults.toggleFull, toggleFull: 'Ctrl+KeyK' }
  assert.equal(shortcutHint('togglePause'), ' (F)')
  assert.equal(shortcutHint('toggleFull'), ' (Ctrl + K)')
  press('KeyK', true)
  press('KeyF')
  keybindings.value = { ...defaults }
  assert.equal(shortcutHint('togglePause'), ' (Space)')
  assert.equal(shortcutHint('toggleFull'), ' (F)')
  press('KeyK', true)
  press('Space')
  press('KeyF')
  assert.deepEqual(actions, ['pause', 'full', 'pause', 'pause', 'full'])
})

// 模拟浏览器按键，验证快退、短按快进和长按临时倍速都不额外唤醒控制栏。
test('方向键调进度不会唤醒播放器控件', async (t) => {
  const { target, scope } = setupShortcutWindow(t)
  let holding = false
  let starts = 0
  let wakes = 0
  const seeks = []
  scope.run(() => usePlayerShortcuts({
    state: ref({ positionSec: 8, durationSec: 12, seekStepSec: 5 }),
    keybindings: ref({}),
    defaultKeys: { seekBack: 'ArrowLeft', seekForward: 'ArrowRight' },
    wakeUI: () => { wakes++ },
    showToast: () => {},
    onStartRightHold: () => { starts++ },
    onReleaseRightHold: () => holding,
    onSeekRelative: (position, delta) => seeks.push([position, delta]),
  }))
  await nextTick()

  // 使用真实的监听器分派，包含系统产生的重复 keydown 和没有对应按下的 keyup。
  function press(type, code, repeat = false) {
    const event = Object.assign(new Event(type, { cancelable: true }), { code, key: code, repeat })
    target.dispatchEvent(event)
  }
  press('keydown', 'ArrowLeft')
  press('keyup', 'ArrowRight')
  press('keydown', 'ArrowRight')
  press('keyup', 'ArrowRight')
  holding = true
  press('keydown', 'ArrowRight')
  press('keydown', 'ArrowRight', true)
  press('keyup', 'ArrowRight')

  assert.equal(starts, 2)
  assert.deepEqual(seeks, [[3, -5], [12, 5]])
  assert.equal(wakes, 0)
})

// 修饰键先松开也必须结束长按，额外的修饰键不应命中单键或较短组合。
test('组合键精确匹配并按主键释放快进', async (t) => {
  const { target, scope } = setupShortcutWindow(t)

  const actions = []
  scope.run(() => usePlayerShortcuts({
    state: ref({ chapters: [] }),
    defaultKeys: { togglePause: 'KeyK' },
    keybindings: ref({ screenshot: 'Ctrl+KeyK', toggleMute: 'Shift+KeyK', seekForward: 'Alt+Shift+KeyK' }),
    onTogglePause: () => actions.push('pause'),
    onScreenshot: () => actions.push('screenshot'),
    onToggleMute: () => actions.push('mute'),
    onStartRightHold: () => actions.push('hold'),
    onReleaseRightHold: () => { actions.push('release'); return true },
  }))
  await nextTick()

  // 在同一个物理键上依次模拟单键、组合键和多余修饰键。
  function send(type, code, modifiers = {}) {
    target.dispatchEvent(Object.assign(new Event(type, { cancelable: true }), { code, ...modifiers }))
  }
  send('keydown', 'KeyK')
  send('keydown', 'KeyK', { ctrlKey: true })
  send('keydown', 'KeyK', { ctrlKey: true, shiftKey: true })
  send('keydown', 'KeyK', { altKey: true, shiftKey: true })
  // 先松开 Alt，系统重复发送的 Shift+K 不应静音或提前结束快进。
  send('keyup', 'AltLeft', { shiftKey: true })
  send('keydown', 'KeyK', { shiftKey: true, repeat: true })
  assert.deepEqual(actions, ['pause', 'screenshot', 'hold'])
  send('keyup', 'ShiftLeft')
  send('keyup', 'KeyK')
  send('keyup', 'KeyK')
  assert.deepEqual(actions, ['pause', 'screenshot', 'hold', 'release'])

  // 窗口失焦后到达的松键不能再次释放，下一次按键应正常匹配。
  actions.length = 0
  send('keydown', 'KeyK', { altKey: true, shiftKey: true })
  target.dispatchEvent(new Event('blur'))
  send('keyup', 'KeyK')
  send('keydown', 'KeyK', { shiftKey: true })
  assert.deepEqual(actions, ['hold', 'release', 'mute'])
})
