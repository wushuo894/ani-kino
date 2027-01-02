export const PLAYBACK_STATE_INTERVAL_MS = 500

// 连续播放时为定时器及跨进程调用预留少量延迟，避免进度刚好在上一帧外推到期后才到达。
const DANMAKU_CLOCK_LIMIT_MS = PLAYBACK_STATE_INTERVAL_MS + 80

// 只在最近一次有效采样后短暂外推，到期后等待下一次进度变化。
export function estimatePlaybackPosition(
  positionSec: number, elapsedMs: number, speed: number, limitMs = PLAYBACK_STATE_INTERVAL_MS,
): number {
  const boundedMs = Math.max(0, Math.min(elapsedMs, limitMs))
  return positionSec + (boundedMs / 1000) * speed
}

// 每个弹幕时钟只保存本次采样的起点和绘制速度，不改变播放器本身的倍速。
export interface DanmakuClock {
  positionSec: number
  wallMs: number
  speed: number
  limitMs: number
}

// 在同一时间轴上读取弹幕位置，绘制和下次校准共用相同的外推上限。
export function danmakuPosition(clock: DanmakuClock, wallMs: number): number {
  return estimatePlaybackPosition(clock.positionSec, wallMs - clock.wallMs, clock.speed, clock.limitMs)
}

// 起播、跳转和恢复时传入空时钟，直接从新位置开始。连续播放时保留上一帧的运动轨迹。
export function syncDanmakuClock(
  previous: DanmakuClock | null, positionSec: number, wallMs: number, speed: number,
): DanmakuClock {
  if (previous && previous.speed > 0 && speed > 0 && wallMs - previous.wallMs <= DANMAKU_CLOCK_LIMIT_MS) {
    const predicted = danmakuPosition(previous, wallMs)
    const drift = positionSec - predicted
    // mpv 的进度按视频帧变化。直接覆盖时钟会把一帧的误差变成滚动停顿或跳动。
    // 小偏差按两秒的校正时间缓慢收敛，单次调速限制在播放倍速的 ±3%。
    if (Math.abs(drift) <= 0.12) {
      const maxCorrection = speed * 0.03
      const correction = Math.max(-maxCorrection, Math.min(maxCorrection, drift / 2))
      return {
        positionSec: predicted, wallMs, speed: speed + correction,
        limitMs: DANMAKU_CLOCK_LIMIT_MS,
      }
    }
  }
  return { positionSec, wallMs, speed, limitMs: PLAYBACK_STATE_INTERVAL_MS }
}
