import { ApiError } from '@/api/client';
import type { Database } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';

export type Kind = Database['kind'];
export type TLS = Database['tls'];

export const kindLabels: Record<Kind, string> = { postgres: 'PostgreSQL', redis: 'Redis' };

export const kinds: Kind[] = ['postgres', 'redis'];

export const tlsLabels: Record<TLS, string> = {
  disable: tr('不加密'),
  require: tr('加密||require'),
  'verify-full': tr('加密并校验证书'),
};

export const tlsModes: TLS[] = ['disable', 'require', 'verify-full'];

/** Failures inside a database, in words about databases rather than platforms. */
const reasons: Record<string, string> = {
  platform_unreachable: tr('无法连接数据库'),
  platform_denied: tr('管理账号的密码错误或权限不足'),
  platform_not_found: tr('账号不存在'),
  platform_rejected: tr('数据库拒绝了这项设置'),
  platform_failed: tr('数据库出错'),
  save_failed: tr('新密码已写入数据库，保存到密钥失败'),
};

/** The message for an error code of the database endpoints; detail tells a missing database from a missing account. */
export function dbMessage(code: string, detail = ''): string {
  if (code === 'platform_not_found' && /database "?[^"]*"? does not exist/i.test(detail))
    return tr('数据库不存在');
  return reasons[code] ?? messageFor(code);
}

/** The message for a failed request to the database endpoints. */
export function dbError(err: unknown): string {
  if (err instanceof ApiError && err.code === 'platform_unreachable') {
    const gateway = gatewayProblem(err.message);
    if (gateway) return gateway;
  }
  if (err instanceof ApiError && reasons[err.code]) return dbMessage(err.code, err.message);
  return errorMessage(err);
}

/** The words for a database out of reach because of its gateway, from the server's detail. */
export function gatewayProblem(detail: string): string | undefined {
  const offline = /gateway (\S+) is offline/.exec(detail);
  if (offline) return tr('内网网关 {offline} 不在线', { offline: offline[1] });
  const elsewhere = /gateway (\S+) is connected to another replica/.exec(detail);
  if (elsewhere)
    return tr('内网网关 {elsewhere} 连接在另一个服务端实例上，稍后再试', { elsewhere: elsewhere[1] });
  if (/gateway port of this server is off/.test(detail)) return tr('服务端没有开启网关端口');
  return undefined;
}

/** Where a connection points: host:port/database. */
export function addressOf(d: Pick<Database, 'host' | 'port' | 'database'>): string {
  const host = d.host.includes(':') ? `[${d.host}]` : d.host;
  return d.database ? `${host}:${d.port}/${d.database}` : `${host}:${d.port}`;
}

/** What temporary accounts of the connection may do, or empty when not set. */
export function grantOf(d: Pick<Database, 'kind' | 'grant_roles' | 'grant_acl'>): string {
  return d.kind === 'redis' ? d.grant_acl : d.grant_roles.join(tr('、'));
}

/** A key's location: payment-api / prod / db / DB_PASSWORD. */
export function keyLabel(r: { project: string; environment: string; folder: string; key: string }): string {
  const folder = r.folder === '/' ? '' : r.folder.replaceAll('/', ' / ');
  return `${r.project} / ${r.environment}${folder} / ${r.key}`;
}

export { untilLabel } from '@/lib/format';
