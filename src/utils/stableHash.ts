// 让同一个种子下的作品顺序保持稳定，供首页随机排序使用。
export function stableHash(value: string, seed: number): number {
  let hash = seed ^ 0x811c9dc5
  for (let i = 0; i < value.length; i++) {
    hash ^= value.charCodeAt(i)
    hash = Math.imul(hash, 0x01000193)
  }
  return hash >>> 0
}
