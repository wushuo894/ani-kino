// 分页游标属于浏览会话，海报数据可以单独过期。next 为 null 表示远端没有下一页。
anikino.createFilteredShelfPager = function () {
  const scopes = new Map()
  const pageSize = 50

  return function (key, start, firstToken, readPage, mapItem, retryMessage) {
    const now = Date.now()
    let state = scopes.get(key)
    if (!state) {
      if (scopes.size >= 16) scopes.delete(scopes.keys().next().value)
      state = { cursors: new Map([[0, [firstToken, 0]]]), pages: new Map(), pending: new Map() }
      scopes.set(key, state)
    }
    const cached = state.pages.get(start)
    if (cached && cached.expiresAt > now) return cached.result
    let pending = state.pending.get(start)
    if (!pending) {
      // 游标丢失时从最近的检查点补扫，每次重试继续同一目标页。
      let position = 0
      for (const offset of state.cursors.keys()) {
        if (offset > position && offset <= start) position = offset
      }
      const [token, index] = state.cursors.get(position)
      pending = { position: position, token: token, index: index, items: [] }
      if (state.pending.size >= 8) state.pending.delete(state.pending.keys().next().value)
      state.pending.set(start, pending)
    }

    // 每次最多读四页原始数据，包括恢复未定位的偏移。
    for (let reads = 0; reads < 4 && pending.items.length < pageSize && pending.token !== null; reads++) {
      const page = readPage(pending.token)
      while (pending.index < page.items.length && pending.items.length < pageSize) {
        const item = mapItem(page.items[pending.index])
        pending.index++
        if (item != null) {
          if (pending.position >= start) pending.items.push(item)
          pending.position++
        }
      }
      if (pending.index === page.items.length) {
        pending.token = page.next
        pending.index = 0
      }
    }
    const finished = pending.token === null
    if (!finished && pending.items.length < pageSize) throw new Error(retryMessage)

    const end = pending.position
    const result = { items: pending.items, total: finished ? end : 0, start: start, nextStart: finished ? 0 : end }
    if (!finished && !state.cursors.has(end)) {
      if (state.cursors.size >= 128) {
        for (const offset of state.cursors.keys()) {
          if (offset === 0) continue
          state.cursors.delete(offset)
          break
        }
      }
      state.cursors.set(end, [pending.token, pending.index])
    }
    if (state.pages.size >= 8) state.pages.delete(state.pages.keys().next().value)
    state.pages.set(start, { result: result, expiresAt: now + 60000 })
    state.pending.delete(start)
    return result
  }
}
