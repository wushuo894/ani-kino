import test from 'node:test'
import assert from 'node:assert/strict'
import {
  changeDanmakuSpeed, danmakuPosition, estimatePlaybackPosition, PLAYBACK_STATE_INTERVAL_MS, syncDanmakuClock,
} from '../src/utils/playbackTiming.ts'

test('单次进度采样只外推一个轮询周期', () => {
  for (const speed of [0.5, 1, 2]) {
    const position = 12
    const lastFrame = estimatePlaybackPosition(position, PLAYBACK_STATE_INTERVAL_MS, speed)
    assert.ok(estimatePlaybackPosition(position, PLAYBACK_STATE_INTERVAL_MS / 2, speed) < lastFrame)
    assert.equal(estimatePlaybackPosition(position, 30_000, speed), lastFrame)
  }
})

test('静止时钟不随墙钟或迟到的动画帧移动', () => {
  assert.equal(estimatePlaybackPosition(12, 1500, 0), 12)
  assert.equal(estimatePlaybackPosition(12, -16, 1), 12)
})

// 复现 #14，23.976 fps 视频在相邻轮询间交替落后一帧和追平，显示器每秒刷新 240 次。
test('连续滚动不会因一帧的采样偏差停住或突跳', () => {
  const hz = 240
  const frameSec = 1001 / 24000
  let clock = syncDanmakuClock(null, 12, 0, 1)
  let last = 12
  for (let frame = 1; frame <= hz * 6; frame++) {
    const ms = frame * 1000 / hz
    const actual = 12 + ms / 1000
    if (ms % PLAYBACK_STATE_INTERVAL_MS === 0) {
      const sample = actual - (frame % hz === 0 ? 0 : frameSec)
      clock = syncDanmakuClock(clock, sample, ms, 1)
    }
    const now = danmakuPosition(clock, ms)
    const step = (now - last) * hz
    assert.ok(step >= 0.969 && step <= 1.031, `第 ${frame} 帧的滚动速度异常 ${step}`)
    assert.ok(Math.abs(now - actual) < frameSec)
    last = now
  }
})

// 模拟 #14 的迟到进度，检查补报前后每一帧都在移动，覆盖漏报整个轮询周期的情况。
test('进度间隔 620、700 和 1000ms 时弹幕保持连续滚动', () => {
  for (const speed of [0.5, 1, 2]) {
    let clock = syncDanmakuClock(null, 10, 0, speed)
    let last = 10
    for (let ms = 5; ms <= 3000; ms += 5) {
      if ([500, 1120, 1820, 2820].includes(ms)) {
        clock = syncDanmakuClock(clock, 10 + ms / 1000 * speed, ms, speed)
      }
      const current = danmakuPosition(clock, ms)
      assert.ok(Math.abs(current - last - 0.005 * speed) < 1e-8, `速度 ${speed}，时刻 ${ms}`)
      last = current
    }
  }
})

// 进度停止上报超过保护时长后仍须冻结，避免弹幕脱离视频。
test('跨过一次漏报，超时后停止外推并接受新位置', () => {
  const start = syncDanmakuClock(null, 10, 0, 2)
  const running = syncDanmakuClock(start, 11, 500, 2)
  assert.ok(danmakuPosition(running, 1030) > danmakuPosition(running, 1000))
  assert.equal(danmakuPosition(running, 1750), 13.5)
  assert.equal(danmakuPosition(running, 30_000), 13.5)
  const resumed = syncDanmakuClock(running, 13.4, 2000, 2)
  assert.equal(danmakuPosition(resumed, 2000), 13.4)
})

// 进度未变时调速不能重置超时，也不能唤醒已冻结的画面。
test('倍速变更沿用当前帧和最后一次采样的超时时间', () => {
  const start = syncDanmakuClock(null, 1, 0, 1)
  const faster = changeDanmakuSpeed(start, 250, 2)
  assert.equal(danmakuPosition(faster, 250), 1.25)
  assert.equal(danmakuPosition(faster, 500), 1.75)
  assert.equal(danmakuPosition(faster, 2000), 3.25)
  assert.equal(changeDanmakuSpeed(faster, 2000, 1).speed, 0)
  const late = syncDanmakuClock(start, 1.5, 700, 1)
  assert.equal(danmakuPosition(late, 700), 1.7)
  assert.ok(late.speed < 1 && late.speed >= 0.92)
})

// 显式跳转、逐帧和倍速切换不能继承上一段的校正速度。
test('跳转直接定位，大幅偏差重新对齐，倍速以播放器为准', () => {
  const start = syncDanmakuClock(null, 12, 0, 1)
  const corrected = syncDanmakuClock(start, 12.46, 500, 1)
  assert.ok(corrected.speed < 1)
  const faster = syncDanmakuClock(corrected, 13, 1000, 2)
  assert.ok(Math.abs(faster.speed - 2) <= 0.06)
  const sought = syncDanmakuClock(null, 12.99, 1000, 1)
  assert.equal(danmakuPosition(sought, 1000), 12.99)
  const jumped = syncDanmakuClock(faster, 45, 1500, 1)
  assert.equal(danmakuPosition(jumped, 1500), 45)
  const frozen = syncDanmakuClock(jumped, 45, 1500, 0)
  assert.equal(danmakuPosition(frozen, 2500), 45)
})
