import { ApiError } from '@/api/client';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { memberMessage } from '../errors';

/** Messages for the error codes of 机器身份; other codes use the members table. */
const messages: Record<string, string> = {
  invalid_name: tr('仅限小写字母、数字与连字符（-），最多 63 个字符'),
  name_taken: tr('名称已被占用'),
  invalid_cidr: tr('不是有效的 CIDR 或 IP 地址'),
  ip_allowlist_empty: tr('至少填写一个 CIDR 或 IP 地址'),
  ip_allowlist_too_long: tr('IP 白名单最多 50 项'),
  expiry_in_past: tr('有效期须晚于现在'),
  invalid_max_renewals: tr('最大续期次数为 1 至 100000'),
  invalid_issuer: tr('Issuer 须为 https 地址'),
  invalid_audience: tr('受众不能为空，也不能包含空格'),
  invalid_repository: tr('格式为 owner/repo'),
  branches_empty: tr('至少填写一个分支'),
  invalid_branch: tr('分支名不正确，只有末尾可以使用 *'),
  invalid_environment: tr('环境名不能包含控制字符'),
  not_found: tr('机器身份不存在或已被删除'),
};

export function machineMessage(code: string): string {
  return messages[code] ?? memberMessage(code);
}

/** The message for a failed request of 机器身份. */
export function machineError(err: unknown): string | undefined {
  if (!err) return undefined;
  if (err instanceof ApiError) {
    const first = err.fields[0];
    if (err.code === 'validation_failed' && first) return machineMessage(first.code);
    return machineMessage(err.code);
  }
  return errorMessage(err);
}

/** The error of one field, matching the location or an item of it, e.g. body.ip_allowlist[2]. */
export function machineFieldError(err: unknown, location: string): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const f = err.fields.find((x) => x.location === location || x.location.startsWith(`${location}[`));
  if (!f) return undefined;
  const item = /\[(\d+)\]$/.exec(f.location);
  const message = machineMessage(f.code);
  return item ? tr('第 {item} 项{message}', { item: Number(item[1]) + 1, message }) : message;
}
