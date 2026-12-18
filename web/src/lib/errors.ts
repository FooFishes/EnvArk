import { ApiError } from '@/api/client';

/**
 * Text shown for each API error code. Errors state the cause; they do not
 * apologize or address the user.
 */
const messages: Record<string, string> = {
  offline: '无法连接服务端',
  internal: '服务端出错',
  bad_request: '请求格式错误',
  validation_failed: '输入不符合要求',
  unauthenticated: '登录已过期',
  forbidden: '无权执行此操作',
  not_found: '对象不存在或已被删除',
  conflict: '内容已被其他用户修改',
  rate_limited: '尝试次数过多，稍后再试',
  sealed: '服务端处于封存状态',
  not_sealed: '服务端已解封',
  key_or_share: '请输入根密钥或分片',
  invalid_root_key: '根密钥不正确',
  wrong_root_key: '根密钥不正确',
  invalid_share: '分片格式不正确',
  share_duplicate: '这个分片已经输入过',
  share_other_set: '这个分片与已输入的分片不属于同一组',
  custody_unchanged: '保管方式没有变化',
  invalid_shares: '分片数量为 2 到 10，解封所需分片不超过分片数量',
  switch_expired: '切换已过期，请重新开始',
  above_instance_max: '超过实例允许的上限',
  above_max: '大于组织可设的最大值',
  rotation_expired: '轮换已过期，请重新开始',
  rotation_key_mismatch: '不是这次轮换生成的根密钥',
  root_key_changed: '根密钥已被其他实例管理员轮换，请重新开始',
  last_instance_admin: '至少保留一名能登录的实例管理员',
  last_org_admin: '操作后组织中将没有可登录的组织管理员',
  password_managed_by_idp: '通过身份提供方登录的用户不能设置密码',
  user_disabled: '用户已停用',
  not_initialized: '实例尚未初始化',
  already_initialized: '实例已初始化',
  invalid_credentials: '账号或密码不正确',
  unseal_login_required: '登录已失效，重新登录',
  mfa_required: '需要完成二次验证',
  invalid_mfa_code: '验证码错误',
  reauth_required: '需要重新验证身份',
  setup_expired: '急救恢复卡已过期，需重新生成',
  name_taken: '名称已被占用',
  key_exists: '键名已存在',
  stale: '内容已被其他用户修改',
  file_too_large: '文件超过当前的大小上限',
  ref_invalid: '来源密钥不存在',
  ref_is_reference: '来源的值本身是引用',
  ref_ambiguous: '来源环境的多个文件夹中有同名的键，在「引用」对话框中选择具体的来源密钥',
  ref_not_readable: '没有来源密钥的读取权限',
  folder_not_found: '文件夹不存在',
  nothing_to_apply: '没有需要保存的改动',
  invalid_name: '仅限小写字母、数字与连字符（-）',
  invalid_key: '仅限字母、数字与下划线，不能以数字开头',
  invalid_username: '仅限字母、数字与 . _ -',
  password_too_short: '密码至少 10 位',
  invalid_value: '单行文本不能包含换行',
  value_too_large: '值超过大小上限',
  invalid_file_name: '文件名无效',
  required: '不能为空',
  // 备份与恢复
  no_backup_target: '还没有存储目标',
  backup_running: '正在生成快照',
  invalid_public_key: '不是有效的 age 公钥',
  invalid_target_name: '仅限字母、数字与 . _ -',
  invalid_endpoint: '地址须以 http:// 或 https:// 开头',
  invalid_bucket: '存储桶名称为 3 至 63 个小写字母、数字、. 或 -',
  invalid_path: '须为绝对路径',
  invalid_retention: '保留份数为 1 至 1000 的整数',
  target_unreachable: '无法连接存储目标',
  target_denied: '存储目标拒绝了凭据',
  target_not_found: '存储桶或目录不存在',
  target_write_failed: '无法写入存储目标',
  snapshot_failed: '生成快照失败',
  interrupted: '服务端在快照完成前停止',
  snapshot_missing: '缺少快照包',
  snapshot_invalid: '不是 EnvArk 快照包',
  snapshot_too_new: '快照包来自更新版本的 EnvArk，需要先升级服务端',
  snapshot_corrupt: '快照包已损坏',
  snapshot_incompatible: '快照包与当前数据库结构不一致',
  backup_key_required: '快照包已用备份公钥加密，需要对应私钥',
  backup_key_invalid: '不是有效的 age 私钥',
  backup_key_mismatch: '私钥与快照包的备份公钥不匹配',
  kit_missing: '缺少急救恢复卡',
  kit_invalid: '不是 EnvArk 急救恢复卡',
  kit_mismatch: '急救恢复卡与快照包不属于同一实例',
  kit_code_invalid: '根密钥恢复码格式不正确',
  restore_running: '另一次恢复正在进行',
  restore_failed: '恢复失败，服务端出错',
  account_disabled: '账号已停用',
  sso_unavailable: '服务端未设置公开地址，单点登录不可用',
  idp_check_failed: '无法连接身份提供方，未保存',
  idp_not_found: '身份提供方不存在或已被移除',
  email_required: '单点登录用户需填写邮箱',
  email_taken: '已有用户以此邮箱等待通过该身份提供方首次登录',
  password_not_allowed: '单点登录用户没有密码',
  sso_state_invalid: '登录请求已过期，或不是在此浏览器发起的',
  sso_failed: '身份提供方未完成登录',
  sso_no_account: '没有与此身份对应的 EnvArk 用户',
  passkey_unavailable: '服务端未启用 Passkey',
  passkey_unsupported: '浏览器不支持 Passkey',
  passkey_cancelled: 'Passkey 验证已取消或超时',
  passkey_exists: '此 Passkey 已绑定',
  invalid_passkey: 'Passkey 未通过验证',
  challenge_expired: 'Passkey 验证已过期',
  passkey_limit: '最多绑定 10 个 Passkey',
  // 命令行登录
  cli_code_invalid: '短码不正确，或没有设备在等待此短码',
  cli_code_expired: '短码已过期',
  cli_code_used: '此短码已被确认过',
  cli_not_allowed: '命令行登录不能执行此操作',
  // 邮箱与重新验证身份
  invalid_email: '邮箱格式不正确',
  email_managed_by_idp: '通过身份提供方登录的用户不能修改自己的邮箱',
  account_locked: '验证失败次数过多，已退出登录，15 分钟内不能登录',
  // 外部同步
  invalid_setting: '格式不正确',
  invalid_repository: '格式为 所有者/仓库名',
  invalid_account_id: '账户 ID 为 32 位十六进制',
  invalid_script: '仅限小写字母、数字与连字符（-）',
  scope_not_found: '项目、环境或文件夹不存在',
  scope_not_readable: '没有绑定范围内全部密钥的读取权限',
  platform_unreachable: '无法连接',
  platform_denied: '凭据无效或权限不足',
  platform_not_found: '目标不存在',
  platform_rejected: '平台拒绝了这个值',
  platform_failed: '平台出错',
  keys_skipped: '部分键未推送',
  sync_targets_bound: '已绑定同步目标，先删除同步目标',
  // 数据库连接、自动轮换与动态凭据
  invalid_database_name: '仅限小写字母、数字与连字符（-），以字母或数字开头',
  database_not_found: '数据库连接不存在',
  project_not_found: '项目不存在',
  database_in_use: '还有自动轮换或未到期的临时账号',
  databases_bound: '项目中还有数据库连接，先删除数据库连接',
  no_dynamic_grant: '数据库连接没有填写临时账号的权限',
  rotation_exists: '这条密钥已开启自动轮换',
  rotation_busy: '正在轮换，稍后再试',
  rotations_bound: '环境中有开启自动轮换的密钥，先关闭自动轮换',
  key_not_found: '密钥不存在',
  key_not_text: '只有单行文本类型的密钥可以开启自动轮换',
  key_is_reference: '引用其他密钥的密钥不能开启自动轮换',
  key_not_writable: '没有这条密钥的写入权限',
  secret_rotated: '已开启自动轮换，不能手动修改',
  save_failed: '新密码已写入数据库，保存到密钥失败',
  // 内网网关
  gateway_not_found: '内网网关不存在',
  gateway_in_use: '还有数据库连接经由这个网关，先修改这些连接',
  gateway_port_off: '服务端没有开启网关端口',
  single_use_spent: '单次有效的授权已用于这个对象',
  invalid_gateway_name: '仅限小写字母、数字与连字符（-），以字母或数字开头',
  invalid_csr: '证书请求无效',
  // KMS
  invalid_key_name: '仅限小写字母、数字与连字符（-），以字母或数字开头',
  invalid_algorithm: '不支持的算法',
  key_purpose_mismatch: '密钥的用途与操作不符',
  // 审批
  environment_protected: '环境已开启审批保护，先关闭审批保护',
  kms_key_protected: 'KMS 密钥已开启审批保护，先关闭审批保护',
  invalid_ca_name: '仅限小写字母、数字与连字符（-），以字母或数字开头',
  ca_not_found: '上级 CA 不存在',
  invalid_validity: '有效期为 1 至 7300 天',
  validity_exceeds_parent: '有效期不能超过上级 CA 的到期时间',
  parent_expired: '上级 CA 已过期',
  ca_has_children: '先删除这个 CA 下的中间 CA',
  parent_revoked: '上级 CA 已吊销',
  ca_revoked: 'CA 已吊销',
  root_not_revocable: '根 CA 不能吊销，只能删除',
  ca_has_templates: '先删除这个 CA 的签发模板',
  ca_not_intermediate: '签发模板只能建在中间 CA 上',
  ca_unusable: 'CA 已吊销或已过期',
  certificate_revoked: '证书已吊销',
  template_not_found: '项目中没有这个签发模板',
  invalid_domain: '域名格式不正确',
  invalid_ip_range: 'IP 段格式不正确',
  template_without_names: '至少填写一个域名或 IP 段',
  request_decided: '请求已被处理',
  reason_required: '请填写拒绝原因',
  not_signing_key: '只有签名密钥可以开启审批保护',
  submitter_unavailable: '提交人已被停用或移除',
  kind_unsupported: '服务端不支持这类请求',
};

/**
 * Why a reference cannot be saved, from the server's explanation: the source
 * project, environment or key is missing, or the key would reference itself.
 */
const refReasons: [RegExp, string][] = [
  [/source project not found/, '来源项目不存在'],
  [/source environment not found/, '来源环境不存在'],
  [/source key was deleted/, '来源已删除'],
  [/cannot reference itself/, '不能引用自身'],
  [/not a reference/, '值不是引用'],
];

function refMessage(detail: string | undefined): string | undefined {
  return refReasons.find(([re]) => re.test(detail ?? ''))?.[1];
}

/** The message for an error code. */
export function messageFor(code: string): string {
  return messages[code] ?? messages.internal ?? '';
}

/** The message for any thrown value. */
export function errorMessage(err: unknown): string {
  // The server names the bound targets, connections or keys after a colon.
  if (
    err instanceof ApiError &&
    ['sync_targets_bound', 'databases_bound', 'rotations_bound'].includes(err.code)
  ) {
    const names = err.message.split(': ')[1];
    return names ? `${messageFor(err.code)}：${names.split(', ').join('、')}` : messageFor(err.code);
  }
  if (err instanceof ApiError && err.code === 'ref_invalid')
    return refMessage(err.message) ?? messageFor(err.code);
  if (err instanceof ApiError) return messageFor(err.code);
  return messageFor('internal');
}

/** The message for one field error of a failed request, using the server's explanation where it tells causes apart. */
export function fieldErrorMessage(f: { code: string; message?: string }): string {
  if (f.code === 'ref_invalid') return refMessage(f.message) ?? messageFor(f.code);
  return messageFor(f.code);
}

/** The message for one field of a failed request, if that field failed. */
export function fieldMessage(err: unknown, location: string): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const f = err.field(location);
  return f ? fieldErrorMessage(f) : undefined;
}
