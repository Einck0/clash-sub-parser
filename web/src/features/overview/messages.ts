export const en = {
  summary: 'Saved inventory and routing', note: 'Each total is confirmed independently. Fetch activity is not node health; unknown totals remain unknown.',
  sources: 'Subscription sources', nodes: 'Nodes in enabled sources', activeNodes: 'Active inventory nodes', groups: 'Policy groups', rules: 'Routing rules',
  readiness: 'Readiness', readinessNote: 'Readiness confirms whether this instance can accept work, not whether every proxy node is healthy.', ready: 'Ready to accept requests',
  open: 'Open workspace',
}
export const zh: Record<keyof typeof en, string> = {
  summary: '已保存的库存与路由', note: '每项总数独立确认。拉取活动不代表节点健康；未知总数保持未知。',
  sources: '订阅来源', nodes: '已启用来源中的节点', activeNodes: '活动库存节点', groups: '策略组', rules: '分流规则',
  readiness: '就绪状态', readinessNote: '就绪接口确认本实例能否接受请求，不代表所有代理节点都健康。', ready: '可以接受请求',
  open: '打开工作区',
}
