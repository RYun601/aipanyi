import test from 'node:test'
import assert from 'node:assert/strict'
import { tradeSideTone, tradeRecordParts } from './tradeSide.js'

test('ordinary fills use their own buy/sell direction', () => {
  assert.deepEqual(tradeRecordParts({ kind: 'fill', side: 'buy' }), { prefix: '', sideText: '买入', sideTone: 'buy' })
  assert.deepEqual(tradeRecordParts({ kind: 'fill', side: 'sell' }), { prefix: '', sideText: '卖出', sideTone: 'sell' })
})

test('corrected fills colour the replacement direction, including a flipped side', () => {
  assert.deepEqual(tradeRecordParts({ kind: 'replace', side: 'sell', targetId: 12 }), { prefix: '修改 #12 · ', sideText: '卖出', sideTone: 'sell' })
  assert.deepEqual(tradeRecordParts({ kind: 'replace', side: 'buy', targetId: 12 }), { prefix: '修改 #12 · ', sideText: '买入', sideTone: 'buy' })
})

test('baseline and void records stay neutral and never become sells', () => {
  assert.deepEqual(tradeRecordParts({ kind: 'baseline', side: 'sell' }), { prefix: '', sideText: '期初持仓', sideTone: 'neutral' })
  assert.deepEqual(tradeRecordParts({ kind: 'void', side: 'sell', targetId: 4 }), { prefix: '', sideText: '撤销 #4', sideTone: 'neutral' })
})

test('unknown or missing direction stays neutral', () => {
  assert.deepEqual(tradeRecordParts({ kind: 'fill', side: 'unknown' }), { prefix: '', sideText: '方向未知', sideTone: 'neutral' })
  assert.equal(tradeSideTone({ kind: 'baseline', side: 'buy' }), 'neutral')
  assert.equal(tradeSideTone({ kind: 'replace', side: 'Sell' }), 'neutral')
})
