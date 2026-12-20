import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const srcDir = fileURLToPath(new URL('../src/', import.meta.url))
const readSrc = rel => fs.readFileSync(path.join(srcDir, rel), 'utf8')

test('ExecutionReceiptCards wires decision_card and crash reconcile without bypassing F14.2', () => {
  const code = readSrc('components/chat/ExecutionReceiptCards.tsx')
  assert.match(code, /'decision_card'/)
  assert.match(code, /\/api\/v1\/decisions\/answer/)
  assert.match(code, /\/api\/v1\/native-intents\/reconcile/)
  assert.match(code, /仅作业务方案选择，不自动放行后续高危命令或权限审批/)
  assert.match(code, /unknown_after_crash/)
})

test('CompanionTaskBanner enforces max 4 visible rows, F14.2 jump, and 3-tile completion ritual', () => {
  const code = readSrc('components/chat/CompanionTaskBanner.tsx')
  assert.match(code, /MAX_VISIBLE_ROWS\s*=\s*4/)
  assert.match(code, /查看原卡与证据/)
  assert.match(code, /收工归档/)
  assert.match(code, /已完成步骤/)
  assert.match(code, /参与助手/)
  assert.match(code, /待跟进事项/)
})

test('resolvePresenceState maps decision, active delegations, and batch completion states', () => {
  const code = readSrc('components/stage/avatarPackApi.ts')
  assert.match(code, /hasPendingDecision/)
  assert.match(code, /activeDelegationCount/)
  assert.match(code, /batchCompleted/)
})
