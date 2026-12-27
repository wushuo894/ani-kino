export const PLAYBACK_STATE_INTERVAL_MS = 500

// 只用实际播放进度外推一个轮询周期，到期后等待下一次进度变化。
export function estimatePlaybackPosition(positionSec: number, elapsedMs: number, speed: number): number {
  const boundedMs = Math.max(0, Math.min(elapsedMs, PLAYBACK_STATE_INTERVAL_MS))
  return positionSec + (boundedMs / 1000) * speed
}
