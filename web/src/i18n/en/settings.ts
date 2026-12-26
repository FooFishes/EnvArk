/** English for texts used only in features/settings. */
export const settings = {
  '仅限 http 或 https 地址': 'Enter an http or https address',
  '最多 {max} 个地址': 'At most {max} addresses',
  '接收提醒的 Webhook': 'Webhooks for reminders',
  '地址可以是内网地址；设置签名密钥后，请求头 X-EnvArk-Signature 带有正文的 HMAC-SHA256 签名':
    'Internal addresses work too. If you set a signing key, the X-EnvArk-Signature header carries an HMAC-SHA256 signature of the body',
  已设置签名密钥: 'Signing key set',
  '添加 Webhook': 'Add webhook',
  'Webhook {n} 地址': 'Address of webhook {n}',
  'Webhook {n} 签名密钥': 'Signing key of webhook {n}',
  '签名密钥（可选）': 'Signing key (optional)',
  发送测试: 'Send test',
  '移除 Webhook {n}': 'Remove webhook {n}',
  清除签名密钥: 'Clear signing key',
  已发送测试事件: 'Test event sent',
  '默认 {default}，组织设置的值超过实例上限，按 {max} 生效':
    '{default} by default; the organization’s value exceeds the instance limit, so {max} applies',
  '默认 {default}': '{default} by default',
  '仅限 1 至 {max} 的整数': 'Enter a whole number from 1 to {max}',
  仅限数字: 'Use digits only',
  '超出 1 KiB 至 {max} 的范围': 'Outside the range of 1 KiB to {max}',
  恢复默认: 'Restore default',
  '移除 {d} 天': 'Remove {d} {d, plural, one {day} other {days}}',
  提前天数: 'Days in advance',
  天数: 'days',
} as const;
