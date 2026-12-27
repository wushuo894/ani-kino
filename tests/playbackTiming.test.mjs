import test from 'node:test'
import assert from 'node:assert/strict'
import { estimatePlaybackPosition, PLAYBACK_STATE_INTERVAL_MS } from '../src/utils/playbackTiming.ts'

test('播放进度停止上报后弹幕时间只外推一个轮询周期', () => {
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
