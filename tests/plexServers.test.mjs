import assert from 'node:assert/strict'
import test from 'node:test'
import { defaultPlexServer } from '../src/utils/plexServers.ts'

test('Plex auto-selects only a unique server or matching address', () => {
  const local = { id: 'local', urls: ['http://192.0.2.1:32400'] }
  const shared = { id: 'shared', urls: ['https://shared.example.test'] }
  assert.equal(defaultPlexServer([local], ''), 'local')
  assert.equal(defaultPlexServer([local, shared], 'https://SHARED.example.test:443/'), 'shared')
  assert.equal(defaultPlexServer([local, shared], 'https://other.example.test'), undefined)
  assert.equal(defaultPlexServer([local, { ...local, id: 'other' }], local.urls[0]), undefined)
})
