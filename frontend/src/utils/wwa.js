const statuses = {
  started: '已开始', running: '进行中', completed: '流程结束', stopped: '手动停止',
  kicked: '异地登录', login_timeout: '登录超时', crashed: '游戏崩溃',
  window_lost: '游戏窗口丢失', process_exit: '助手异常退出', failed: '任务失败',
}

const categories = {
  boss: '周本', tacet: '无音区', forgery: '凝素领域', training: '模拟训练', enemy: '强敌讨伐',
}

function displayNames(names) {
  return names.map(name => name.replace(/残[象像]聚落$/, '') || name).join('、')
}

// Details 已由总览接口按游戏日过滤。完整名称用于匹配，最后才简化显示。
function summarizeSettlement(report) {
  const targets = new Set()
  const cleared = new Set(Object.keys(report.Cleared ?? {}).filter(name => report.Cleared[name]))
  const locked = new Set()
  for (const item of report.Details ?? []) {
    if (item.Kind !== 'settlement') continue
    for (const name of item.Targets ?? []) targets.add(name)
    for (const name of item.Cleared ?? []) cleared.add(name)
    for (const name of item.Locked ?? []) locked.add(name)
  }
  if (!targets.size && !cleared.size) return null

  const remaining = [...targets].filter(name => !cleared.has(name))
  const count = targets.size - remaining.length
  let progress = `聚落 · 已清理 ${cleared.size} 个`
  if (targets.size) {
    progress = `聚落 ${count}/${targets.size}${remaining.length ? '' : ' · 全部已清理'}`
  }
  return {
    progress,
    cleared: displayNames([...cleared]),
    pending: displayNames(remaining.filter(name => !locked.has(name))),
    locked: displayNames(remaining.filter(name => locked.has(name))),
  }
}

export function formatWWA(report) {
  if (!report?.Status) return null
  const claims = Object.entries(report.Claims ?? {}).map(([key, count]) => {
    const split = key.indexOf('/')
    const category = categories[key.slice(0, split)]
    const name = key.slice(split + 1)
    const label = category && !name.includes(category) ? category + ' ' + name : name
    return { key, label, count, cost: report.Costs?.[key] ?? 0 }
  })
  const weekly = []
  if (report.Wins) weekly.push(`游园通关 ${report.Wins} 次`)
  if (report.Failures) weekly.push(`游园失败 ${report.Failures} 次`)
  if (report.Left === 0) weekly.push('周本次数已用完')
  else if (report.Left != null) weekly.push(`周本剩余 ${report.Left} 次`)
  return {
    status: statuses[report.Status] ?? report.Status,
    claims,
    settlement: summarizeSettlement(report),
    weekly: weekly.join(' · '),
  }
}
