/** English for texts used only in features/inbox. */
export const inbox = {
  通知: 'Notifications',
  '通知，{n} 条未读': 'Notifications, {n} unread',
  '，未读': ', unread',
  全部标为已读: 'Mark all as read',
  查看全部通知: 'View all notifications',
  没有需要处理的通知: 'You’re all caught up',
  '证书到期、待审批的请求与快照失败会显示在这里':
    'Expiring certificates, requests to approve and failed snapshots show up here',
  没有未读的通知: 'No unread notifications',
  '未读（{count}）': 'Unread ({count})',
  尽快处理: 'Needs attention',
  稍后处理: 'Up next',
  '证书 {name} 已过期': 'Certificate {name} has expired',
  '证书 {name} {days} 天后到期':
    'Certificate {name} expires in {days} {days, plural, one {day} other {days}}',
  '{name} 请求变更密钥': '{name} wants to change secrets',
  '{name} 请求回滚密钥': '{name} wants to roll back a secret',
  '{name} 请求回滚环境': '{name} wants to roll back an environment',
  '{name} 请求签名': '{name} wants a signature',
  最近一次快照失败: 'The last snapshot failed',
} as const;
