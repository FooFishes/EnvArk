import { ApiError } from '@/api/client';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';

/** Why saving a provider failed its check, by the reason the server gives. */
const checkReasons: Record<string, (value: unknown) => string> = {
  discovery_unreachable: () => tr('无法连接 Issuer URL'),
  discovery_status: (v) => tr('Issuer URL 下的 /.well-known/openid-configuration 返回 {v}', { v: String(v) }),
  discovery_invalid: () => tr('Issuer URL 下的 /.well-known/openid-configuration 不是有效的 OIDC 配置'),
  issuer_mismatch: (v) => tr('身份提供方声明的 Issuer 为 {v}，与填写的不一致', { v: String(v) }),
  code_flow_unsupported: () => tr('身份提供方不支持授权码登录'),
  pkce_unsupported: () => tr('身份提供方不支持 PKCE（S256）'),
  jwks_unreachable: () => tr('无法获取身份提供方的签名公钥'),
  token_unreachable: () => tr('无法连接身份提供方的令牌端点'),
  invalid_client: () => tr('Client ID 或 Client Secret 不正确'),
  unauthorized_client: () => tr('此客户端未获准使用授权码登录'),
};

/** Messages for field errors of the provider form; other codes use the shared table. */
const fieldMessages: Record<string, string> = {
  invalid_name: tr('名称为 1 至 64 个字符'),
  invalid_issuer: tr('Issuer URL 需为 https 地址'),
  required: tr('不能为空'),
};

/** The cause of a failed check, when the request failed it: Issuer URL 下的 … 返回 404. */
export function checkFailure(err: unknown): string | undefined {
  if (!(err instanceof ApiError) || err.code !== 'idp_check_failed') return undefined;
  const f = err.fields[0];
  const reason = f && checkReasons[f.code];
  return reason ? reason(f.value) : messageFor('idp_check_failed');
}

/** The message for one field of the form, if the server rejected it. */
export function idpFieldError(err: unknown, field: string): string | undefined {
  if (!(err instanceof ApiError) || err.code === 'idp_check_failed') return undefined;
  const f = err.field(`body.${field}`);
  return f ? (fieldMessages[f.code] ?? messageFor(f.code)) : undefined;
}

/** The message for a failure that is not about one field. */
export function idpError(err: unknown): string | undefined {
  if (!err) return undefined;
  if (err instanceof ApiError && err.fields.length > 0) return undefined;
  return errorMessage(err);
}

/** Why removing a provider failed: its users could no longer log in, so an administrator must remain. */
export function removeError(err: unknown): string {
  if (err instanceof ApiError && err.code === 'last_org_admin') {
    return tr('移除后组织中将没有可登录的组织管理员，先为这些用户更换登录方式');
  }
  if (err instanceof ApiError && err.code === 'last_instance_admin') {
    return tr('移除后将没有可登录的实例管理员，先为这些用户更换登录方式');
  }
  return errorMessage(err);
}
