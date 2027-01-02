export const PLAYBACK_STATE_INTERVAL_MS = 500

// 弹幕独立按单调时钟推进。允许跨过一次漏报和半个周期的调度抖动，长时间断报才冻结。
const DANMAKU_CLOCK_LIMIT_MS = PLAYBACK_STATE_INTERVAL_MS * 2.5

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

// 仅倍速变化时以当前画面为锚点，不能把切换倍速误认为收到了新的播放进度。
export function changeDanmakuSpeed(clock: DanmakuClock, wallMs: number, speed: number): DanmakuClock {
  const remaining = Math.max(0, clock.limitMs - (wallMs - clock.wallMs))
  return {
    positionSec: danmakuPosition(clock, wallMs), wallMs,
    speed: clock.speed > 0 && remaining > 0 ? speed : 0, limitMs: remaining,
  }
}

// 起播、跳转和恢复时传入空时钟，直接从新位置开始。连续播放时保留上一帧的运动轨迹。
export function syncDanmakuClock(
  previous: DanmakuClock | null, positionSec: number, wallMs: number, speed: number,
): DanmakuClock {
  if (previous && previous.speed > 0 && speed > 0 && wallMs - previous.wallMs <= previous.limitMs) {
    const predicted = danmakuPosition(previous, wallMs)
    const drift = positionSec - predicted
    // mpv 的进度按视频帧变化。直接覆盖时钟会把一帧的误差变成滚动停顿或跳动。
    // 小偏差按两秒缓慢收敛。短时迟到的采样允许稍快地追平，避免把延迟直接变成位移。
    if (Math.abs(drift) <= Math.max(0.12, speed * 0.3)) {
      const maxCorrection = speed * (Math.abs(drift) <= 0.12 ? 0.03 : 0.08)
      const correction = Math.max(-maxCorrection, Math.min(maxCorrection, drift / 2))
      return {
        positionSec: predicted, wallMs, speed: speed + correction,
        limitMs: DANMAKU_CLOCK_LIMIT_MS,
      }
    }
  }
  return { positionSec, wallMs, speed, limitMs: DANMAKU_CLOCK_LIMIT_MS }
}
