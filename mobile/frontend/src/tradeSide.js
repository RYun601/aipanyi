const SIDE_TEXT = { buy: '买入', sell: '卖出' }

export function tradeSideTone(item) {
  if (!item || (item.kind !== 'fill' && item.kind !== 'replace')) return 'neutral'
  return Object.hasOwn(SIDE_TEXT, item.side) ? item.side : 'neutral'
}

export function tradeRecordParts(item) {
  if (!item) return { prefix: '', sideText: '', sideTone: 'neutral' }
  if (item.kind === 'baseline') return { prefix: '', sideText: '期初持仓', sideTone: 'neutral' }
  if (item.kind === 'void') return { prefix: '', sideText: '撤销 #' + item.targetId, sideTone: 'neutral' }
  if (item.kind !== 'fill' && item.kind !== 'replace') return { prefix: '', sideText: '记录', sideTone: 'neutral' }
  return {
    prefix: item.kind === 'replace' ? '修改 #' + item.targetId + ' · ' : '',
    sideText: SIDE_TEXT[item.side] || '方向未知',
    sideTone: tradeSideTone(item),
  }
}
