import test from 'node:test'
import assert from 'node:assert/strict'
import { effectScope, nextTick, ref } from 'vue'
import { usePlayerShortcuts } from '../src/composables/player/usePlayerShortcuts.ts'

// 模拟浏览器按键，验证快退、短按快进和长按临时倍速都不额外唤醒控制栏。
test('方向键调进度不会唤醒播放器控件', async (t) => {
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

  const actions = []
  scope.run(() => usePlayerShortcuts({
    state: ref({ chapters: [] }),
    defaultKeys: { togglePause: 'KeyK' },
    keybindings: ref({ screenshot: 'Ctrl+KeyK', seekForward: 'Alt+Shift+KeyK' }),
    onTogglePause: () => actions.push('pause'),
    onScreenshot: () => actions.push('screenshot'),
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
  send('keyup', 'AltLeft')
  send('keyup', 'KeyK')
  assert.deepEqual(actions, ['pause', 'screenshot', 'hold', 'release'])
})
