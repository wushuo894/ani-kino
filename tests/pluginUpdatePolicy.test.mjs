import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  isPluginUpdatable,
  nextPluginCheckAt,
  PLUGIN_CHECK_STARTUP_DELAY,
  PLUGIN_UPDATE_TTL,
} from '../src/utils/pluginUpdatePolicy.ts'

test('首次插件检查至少延迟十秒，并等待已有索引过期', () => {
  const started = Date.UTC(2026, 11, 28)
  const startupCheck = started + PLUGIN_CHECK_STARTUP_DELAY
  assert.equal(nextPluginCheckAt(startupCheck, 0, 0), started + 10_000)
  assert.equal(nextPluginCheckAt(startupCheck, started - 20 * 60_000, 0), started + 40 * 60_000)
  assert.equal(nextPluginCheckAt(startupCheck, started - PLUGIN_UPDATE_TTL, 0), startupCheck)
  assert.equal(nextPluginCheckAt(startupCheck, 0, started + 5 * 60_000), started + 5 * 60_000)
})

test('首页只统计已经安装、能更新且兼容的插件', () => {
  const available = { installed: true, hasUpdate: true, compatible: true }
  assert.equal(isPluginUpdatable(available), true)
  assert.equal(isPluginUpdatable({ ...available, installed: false }), false)
  assert.equal(isPluginUpdatable({ ...available, hasUpdate: false }), false)
  assert.equal(isPluginUpdatable({ ...available, compatible: false }), false)
})
