import { test } from 'node:test'
import assert from 'node:assert/strict'
import { formatWWA } from './wwa.js'

const report = { Status: 'completed', Spent: 0 }
const first = '甲残象聚落'
const second = '乙残象聚落'
const third = '丙残象聚落'
const targets = [first, second, third]
const settlement = { Kind: 'settlement', Targets: targets }

test('累计快照和多次运行按完整目标名去重，清理优先于未解锁和待确认', () => {
  const log = formatWWA({
    ...report,
    Cleared: { [first]: true, 额外地点: true },
    Details: [
      { ...settlement, Pending: targets, Locked: [first, third] },
      { ...settlement, Cleared: [first], Locked: [third, '非目标'] },
    ],
  })
  assert.equal(log.settlement.progress, '聚落 1/3')
  assert.equal(log.settlement.pending, '乙')
  assert.equal(log.settlement.locked, '丙')
  assert.equal(log.settlement.cleared, '甲、额外地点')
})

test('全部清理、未知目标和无记录', () => {
  const full = formatWWA({ ...report, Details: [settlement, { ...settlement, Cleared: targets }] })
  assert.equal(full.settlement.progress, '聚落 3/3 · 全部已清理')
  assert.equal(full.settlement.pending, '')
  assert.equal(full.settlement.locked, '')
  const unknown = formatWWA({ ...report, Cleared: { A: true, B: true, C: true } })
  assert.equal(unknown.settlement.progress, '聚落 · 已清理 3 个')
  assert.equal(formatWWA(report).settlement, null)
})

test('周本零次和未知分开显示，保留领奖次数、斜线和零消耗', () => {
  const key = 'tacet/无音区A/B'
  const log = formatWWA({ ...report, Claims: { [key]: 2 }, Costs: { [key]: 0 }, Left: 0 })
  assert.equal(log.weekly, '周本次数已用完')
  assert.deepEqual(log.claims, [{ key, label: '无音区A/B', count: 2, cost: 0 }])
  assert.equal(formatWWA({ ...report, Left: null }).weekly, '')
})
