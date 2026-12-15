import { ApiError } from '@/api/client';
import { errorMessage, messageFor } from '@/lib/errors';

/** Messages for the error codes of 成员与权限; other codes use the shared table. */
const messages: Record<string, string> = {
  last_org_admin: '操作后组织中将没有可登录的组织管理员',
  self_not_allowed: '不能停用自己',
  not_a_member: '不是本组织的用户',
  role_not_found: '身份不存在或已被删除',
  subject_not_found: '授权对象不存在或已被删除',
  group_not_found: '用户组不存在或已被删除',
  invalid_scope: '授权范围格式不正确',
  environment_not_found: '项目中没有这个环境',
  kms_key_not_found: '项目中没有这把 KMS 密钥',
  certificate_not_found: '项目中没有这张证书',
  template_not_found: '项目中没有这个签发模板',
  database_not_found: '项目中没有这个数据库连接',
  machine_cannot_manage: '机器身份不能管理 KMS 密钥或数据库连接',
  password_too_short: '密码至少 10 位',
  invalid_username: '仅限字母、数字与 . _ -',
  invalid_email: '邮箱格式不正确',
  invalid_name: '名称为 1 至 64 个字符',
  invalid_action: '动作权限无效',
  expiry_in_past: '到期时间须晚于现在',
  single_use_manage: '单次有效的授权不能包含管理权限',
  single_use_spent: '单次有效的授权已用于这个对象',
  unknown_setting: '设置项不存在',
  invalid_level: '权限只能是查看或修改',
  forbidden: '无权执行此操作',
};

export function memberMessage(code: string): string {
  return messages[code] ?? messageFor(code);
}

/** The message for a failed request of this area. */
export function memberError(err: unknown): string | undefined {
  if (!err) return undefined;
  if (err instanceof ApiError) {
    // Field errors carry the precise cause; show the first one when nobody shows it under a field.
    const first = err.fields[0];
    if (err.code === 'validation_failed' && first) return memberMessage(first.code);
    return memberMessage(err.code);
  }
  return errorMessage(err);
}

/** The message for one field of a failed request, matching the location or a prefix of it. */
export function memberFieldError(err: unknown, location: string): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const f = err.fields.find((x) => x.location === location || x.location.startsWith(`${location}[`));
  return f ? memberMessage(f.code) : undefined;
}

/** Whether a failed request has an error for one of the given fields. */
export function hasFieldError(err: unknown, locations: string[]): boolean {
  return locations.some((l) => memberFieldError(err, l) !== undefined);
}
