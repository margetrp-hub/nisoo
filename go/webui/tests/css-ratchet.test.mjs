import test from 'node:test'
import assert from 'node:assert/strict'
import { increases, measure } from './css-ratchet.mjs'

const a = '.a { --ink: #fff; color: #aabbcc; }'
const b = '.b { -webkit-backdrop-filter: blur(2px) !important; }'
const baseline = measure([['a.css', a + b]])

test('individual metrics cannot offset each other', () => {
  const more = css => increases(baseline, measure([['new.css', css]]))
  assert.deepEqual(more(a + '.b { color: rgba(0,0,0,.5) }'), ['directColors'])
  assert.deepEqual(more(b + '.c { color: inherit !important }'), ['important'])
  assert.deepEqual(more(b + '.c { backdrop-filter: none }'), ['backdrop'])
})

test('removal lowers the next baseline', () => {
  const less = measure([['a.css', b]])
  assert.deepEqual(increases(baseline, less), [])
  assert.deepEqual(increases(less, baseline), ['directColors'])
})

test('splits and renames preserve counts, comments and variables are excluded', () => {
  const split = measure([['c.css', a], ['d.css', b + '/* color: #abc !important */']])
  assert.deepEqual(split.counts, baseline.counts)
  assert.deepEqual(split.counts, { allColors: 2, directColors: 1, important: 1, backdrop: 1 })
  assert.throws(() => measure([['broken.css', '.a {']]))
})
