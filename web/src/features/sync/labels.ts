import type { SyncTarget } from '@/api/gen/types.gen';
import { tr } from '@/i18n';

export type Provider = SyncTarget['provider'];

/** The platforms, in the order the form offers them. */
export const providers: Provider[] = ['github', 'jenkins', 'cloudflare'];

export const providerLabels: Record<Provider, string> = {
  github: 'GitHub Actions',
  jenkins: 'Jenkins',
  cloudflare: 'Cloudflare Workers',
};

/** Why a key was left out of a run. */
const skipReasons: Record<string, string> = {
  duplicate_name: tr('不同文件夹中有同名的键'),
  name_invalid: tr('键名不符合平台的命名规则'),
  name_reserved: tr('平台保留的名称'),
  value_too_large: tr('值超过平台的大小上限'),
  platform_rejected: tr('平台拒绝了这个值'),
  ref_invalid: tr('来源已删除'),
};

export function skipReason(code: string): string {
  return skipReasons[code] ?? code;
}

/** Where a target is bound: payment-api / prod, or payment-api / prod / ai. */
export function scopeLabel(t: Pick<SyncTarget, 'project' | 'environment' | 'folder'>): string {
  const base = `${t.project} / ${t.environment}`;
  return t.folder === '/' ? base : `${base}${t.folder.replaceAll('/', ' / ')}`;
}
