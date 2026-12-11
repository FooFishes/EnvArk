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
  forbidden: '没有权限执行此操作',
  not_found: '对象不存在或已被删除',
  conflict: '内容已被其他人修改',
  rate_limited: '尝试次数过多，稍后再试',
  sealed: '根密钥未加载',
  not_initialized: '实例尚未初始化',
  already_initialized: '实例已初始化',
  invalid_credentials: '账号或密码不正确',
  mfa_required: '需要完成二次验证',
  invalid_mfa_code: '验证码错误',
  reauth_required: '需要重新验证身份',
  setup_expired: '急救恢复卡已过期，需重新生成',
  name_taken: '名称已被占用',
  key_exists: '键名已存在',
  stale: '内容已被其他人修改',
  file_too_large: '文件超过大小上限',
  ref_invalid: '来源已删除',
  ref_is_reference: '来源的值本身是引用',
  ref_ambiguous: '来源环境中有多个同名的键',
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
};

/** The message for an error code. */
export function messageFor(code: string): string {
  return messages[code] ?? messages.internal ?? '';
}

/** The message for any thrown value. */
export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) return messageFor(err.code);
  return messageFor('internal');
}

/** The message for one field of a failed request, if that field failed. */
export function fieldMessage(err: unknown, location: string): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const f = err.field(location);
  return f ? messageFor(f.code) : undefined;
}
