import assert from 'node:assert/strict'
import test from 'node:test'
import { formatRenderOutput } from '../src/utils/mediaTrackFormat.ts'

// 统计值只取渲染目标，即使源片与解码帧均为 HDR，也允许播放器输出 SDR。
test('渲染输出独立展示传输曲线和目标色域', () => {
  const info = { playbackReady: true, displayPrimaries: 'BT.2020', sourceColorInfo: 'HDR10', colorInfo: 'PQ (HDR)' }
  assert.equal(formatRenderOutput({ ...info, displayOutput: 'sdr' }), 'SDR · BT.2020')
  assert.equal(formatRenderOutput({ ...info, displayOutput: 'hdr-pq' }), 'HDR · BT.2020 · PQ')
  assert.equal(formatRenderOutput({ playbackReady: true, displayOutput: 'hdr-hlg' }), 'HDR · HLG')
  assert.equal(formatRenderOutput({ ...info, displayOutput: 'linear' }), '线性 · BT.2020')
  assert.equal(formatRenderOutput({ playbackReady: true, displayOutput: 'scrgb' }), 'scRGB')
})

// 首帧前不沿用旧会话数据，缺少颜色属性时也不宣称输出异常。
test('等待首帧、缺失报告和未知范围分别提示', () => {
  assert.equal(formatRenderOutput({ playbackReady: false, displayOutput: 'hdr-edr', hdrEdr: true }), '等待首帧')
  assert.equal(formatRenderOutput({ playbackReady: true, sourceColorInfo: 'HDR10' }), '内核未提供输出信息')
  assert.equal(formatRenderOutput({ playbackReady: true, displayOutput: 'unknown' }), '范围未知')
  assert.equal(formatRenderOutput({ playbackReady: true, displayPrimaries: 'BT.709' }), '范围未知 · BT.709')
})

// macOS 兼容当前的 SDR / EDR 状态及旧版布尔字段。
test('macOS 保留已呈现的动态范围', () => {
  assert.equal(formatRenderOutput({ playbackReady: true, displayOutput: 'sdr' }), 'SDR')
  assert.equal(formatRenderOutput({ playbackReady: true, displayOutput: 'hdr-edr' }), 'HDR · macOS EDR')
  assert.equal(formatRenderOutput({ playbackReady: true, hdrEdr: true }), 'HDR · macOS EDR')
})
