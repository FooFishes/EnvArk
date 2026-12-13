import { ApiError } from '@/api/client';
import type { Database } from '@/api/gen/types.gen';
import { errorMessage, messageFor } from '@/lib/errors';

export type Kind = Database['kind'];
export type TLS = Database['tls'];

export const kindLabels: Record<Kind, string> = { postgres: 'PostgreSQL', redis: 'Redis' };

export const kinds: Kind[] = ['postgres', 'redis'];

export const tlsLabels: Record<TLS, string> = {
  disable: '不加密',
  require: '加密',
  'verify-full': '加密并校验证书',
};

export const tlsModes: TLS[] = ['disable', 'require', 'verify-full'];

/** Failures inside a database, in words about databases rather than platforms. */
const reasons: Record<string, string> = {
  platform_unreachable: '无法连接数据库',
  platform_denied: '管理账号的密码错误或权限不足',
  platform_not_found: '账号或数据库不存在',
  platform_rejected: '数据库拒绝了这项设置',
  platform_failed: '数据库出错',
  save_failed: '新密码已写入数据库，保存到密钥失败',
};

/** The message for an error code of the database endpoints. */
export function dbMessage(code: string): string {
  return reasons[code] ?? messageFor(code);
}

/** The message for a failed request to the database endpoints. */
export function dbError(err: unknown): string {
  if (err instanceof ApiError && err.code === 'platform_unreachable') {
    const gateway = gatewayProblem(err.message);
    if (gateway) return gateway;
  }
  if (err instanceof ApiError && reasons[err.code]) return reasons[err.code] ?? '';
  return errorMessage(err);
}

/** The words for a database out of reach because of its gateway, from the server's detail. */
export function gatewayProblem(detail: string): string | undefined {
  const offline = /gateway (\S+) is offline/.exec(detail);
  if (offline) return `内网网关 ${offline[1]} 不在线`;
  const elsewhere = /gateway (\S+) is connected to another replica/.exec(detail);
  if (elsewhere) return `内网网关 ${elsewhere[1]} 连接在另一个服务端实例上，稍后再试`;
  if (/gateway port of this server is off/.test(detail)) return '服务端没有开启网关端口';
  return undefined;
}

/** Where a connection points: host:port/database. */
export function addressOf(d: Pick<Database, 'host' | 'port' | 'database'>): string {
  const host = d.host.includes(':') ? `[${d.host}]` : d.host;
  return d.database ? `${host}:${d.port}/${d.database}` : `${host}:${d.port}`;
}

/** What temporary accounts of the connection may do, or empty when not set. */
export function grantOf(d: Pick<Database, 'kind' | 'grant_roles' | 'grant_acl'>): string {
  return d.kind === 'redis' ? d.grant_acl : d.grant_roles.join('、');
}

/** A key's location: payment-api / prod / db / DB_PASSWORD. */
export function keyLabel(r: { project: string; environment: string; folder: string; key: string }): string {
  const folder = r.folder === '/' ? '' : r.folder.replaceAll('/', ' / ');
  return `${r.project} / ${r.environment}${folder} / ${r.key}`;
}

/** Time ahead in Chinese: 即将, 40 分钟后, 5 小时后, 18 天后. */
export function untilLabel(iso: string, now = Date.now()): string {
  const minutes = Math.floor((Date.parse(iso) - now) / 60_000);
  if (minutes < 1) return '即将';
  if (minutes < 60) return `${minutes} 分钟后`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时后`;
  return `${Math.floor(hours / 24)} 天后`;
}
