import type { KmsKey, KmsUsage } from '@/api/gen/types.gen';
import { tr } from '@/i18n';

export type Algorithm = KmsKey['algorithm'];

/** Algorithms in the order the form offers them, grouped by purpose. */
export const algorithms: { id: Algorithm; label: string; purpose: KmsKey['purpose'] }[] = [
  { id: 'ecdsa-p256', label: 'ECDSA P-256', purpose: 'sign' },
  { id: 'ecdsa-p384', label: 'ECDSA P-384', purpose: 'sign' },
  { id: 'rsa-2048', label: 'RSA 2048', purpose: 'sign' },
  { id: 'rsa-3072', label: 'RSA 3072', purpose: 'sign' },
  { id: 'rsa-4096', label: 'RSA 4096', purpose: 'sign' },
  { id: 'aes-256-gcm', label: 'AES-256-GCM', purpose: 'encrypt' },
];

export function algorithmLabel(id: string): string {
  return algorithms.find((a) => a.id === id)?.label ?? id;
}

export const purposeLabels: Record<KmsKey['purpose'], string> = {
  sign: tr('签名'),
  encrypt: tr('加解密'),
};

export const operationLabels: Record<KmsUsage['operation'], string> = {
  sign: tr('签名'),
  verify: tr('验签'),
  encrypt: tr('加密'),
  decrypt: tr('解密'),
};

/** A long digest shortened for a table cell: 3f9a…c21b. */
export function shortDigest(hex: string): string {
  return hex.length > 16 ? `${hex.slice(0, 8)}…${hex.slice(-8)}` : hex;
}
