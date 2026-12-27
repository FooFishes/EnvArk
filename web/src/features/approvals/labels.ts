import type { ApprovalItemView, ApprovalRequestView } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import type { TagVariant } from '@/ui/Tag';

export const kindLabels: Record<ApprovalRequestView['kind'], string> = {
  secret_change: tr('密钥变更'),
  secret_rollback: tr('密钥回滚'),
  environment_rollback: tr('环境回滚'),
  kms_sign: tr('签名'),
};

export const statusLabels: Record<ApprovalRequestView['status'], string> = {
  pending: tr('待审批'),
  approved: tr('已批准'),
  rejected: tr('已拒绝'),
  withdrawn: tr('已撤回'),
  expired: tr('已过期'),
  failed: tr('已失效'),
};

export const statusVariants: Record<ApprovalRequestView['status'], TagVariant> = {
  pending: 'ink',
  approved: 'outline',
  rejected: 'danger',
  withdrawn: 'weak',
  expired: 'weak',
  failed: 'danger',
};

export const opLabels: Record<ApprovalItemView['op'], string> = {
  create: tr('新增'),
  update: tr('修改'),
  delete: tr('删除'),
  rollback: tr('回滚'),
};

/** Why an approved request could not apply. */
const failures: Record<string, string> = {
  stale: tr('密钥在提交后被改动'),
  key_exists: tr('键名已被占用'),
  folder_not_found: tr('文件夹已被删除'),
  forbidden: tr('提交人已没有权限'),
  submitter_unavailable: tr('提交人已被停用或移除'),
  single_use_spent: tr('单次有效的临时授权在批准前已被使用'),
  ref_invalid: tr('引用的来源已删除'),
  ref_is_reference: tr('引用的来源本身已是引用'),
  ref_ambiguous: tr('来源环境的多个文件夹中有同名的键'),
  ref_not_readable: tr('提交人已没有来源密钥的读取权限'),
  secret_rotated: tr('密钥已开启自动轮换'),
  file_too_large: tr('文件超过当前的大小上限'),
  not_found: tr('要回滚到的版本已不存在'),
  invalid_scheme: tr('签名方案与密钥不符'),
};

export function failureLabel(code: string | undefined): string {
  return (code && failures[code]) || tr('无法执行');
}

/** The protected object: payment-api/prod or payment-api/android-release. */
export function targetLabel(r: Pick<ApprovalRequestView, 'project' | 'environment' | 'kms_key'>): string {
  return `${r.project}/${r.environment ?? r.kms_key ?? ''}`;
}
