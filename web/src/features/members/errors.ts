import { ApiError } from '@/api/client';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';

/** Messages for the error codes of 成员与权限; other codes use the shared table. */
const messages: Record<string, string> = {
  last_org_admin: tr('操作后组织中将没有可登录的组织管理员'),
  self_not_allowed: tr('不能停用自己'),
  not_a_member: tr('不是本组织的用户'),
  role_not_found: tr('身份不存在或已被删除'),
  subject_not_found: tr('授权对象不存在或已被删除'),
  group_not_found: tr('用户组不存在或已被删除'),
  invalid_scope: tr('授权范围格式不正确'),
  environment_not_found: tr('项目中没有这个环境'),
  kms_key_not_found: tr('项目中没有这把 KMS 密钥'),
  certificate_not_found: tr('项目中没有这张证书'),
  template_not_found: tr('项目中没有这个签发模板'),
  database_not_found: tr('项目中没有这个数据库连接'),
  machine_cannot_manage: tr('机器身份不能管理 KMS 密钥或数据库连接'),
  password_too_short: tr('密码至少 10 位'),
  invalid_username: tr('仅限字母、数字与 . _ -'),
  invalid_email: tr('邮箱格式不正确'),
  invalid_name: tr('名称为 1 至 64 个字符'),
  invalid_action: tr('动作权限无效'),
  expiry_in_past: tr('到期时间须晚于现在'),
  single_use_manage: tr('单次有效的授权不能包含管理权限'),
  single_use_spent: tr('单次有效的授权已用于这个对象'),
  unknown_setting: tr('设置项不存在'),
  invalid_level: tr('权限只能是查看或修改'),
  email_required: tr('没有初始密码时需填写邮箱'),
  email_taken: tr('此邮箱已被其他账号使用'),
  email_or_username: tr('邮箱与用户名只能填写一个'),
  user_not_found: tr('没有这个用户名的账号'),
  already_member: tr('已是本组织的用户'),
  already_invited: tr('已邀请过，等待对方接受'),
  account_shared: tr('该账号还属于其他组织，只能由本人或实例管理员修改'),
  forbidden: tr('无权执行此操作'),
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
