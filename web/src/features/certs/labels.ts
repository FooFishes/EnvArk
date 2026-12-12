import type {
  Ca,
  CertSummary,
  CreateCaInputBody,
  ExportCertInputBody,
  RevokeCaInputBody,
  Template,
} from '@/api/gen/types.gen';

export type CertCategory = CertSummary['category'];
export type CertStatus = CertSummary['status'];
export type SourceFormat = CertSummary['source_format'];
export type ExportFormat = ExportCertInputBody['format'];

export const categoryLabels: Record<CertCategory, string> = {
  web: 'Web 服务器',
  mobile: '移动与推送',
  payment: '支付',
  client: '客户端身份',
};

export const categories = Object.keys(categoryLabels) as CertCategory[];

export const sourceFormatLabels: Record<SourceFormat, string> = {
  pem: 'PEM',
  der: 'DER',
  pkcs12: 'PKCS#12',
  jks: 'JKS',
  pkcs8: 'PKCS#8 私钥',
};

export const exportFormats: { format: ExportFormat; label: string; ext: string; use: string }[] = [
  { format: 'pem', label: 'PEM', ext: '.pem', use: 'Nginx、Caddy 等 Web 服务器' },
  { format: 'pkcs12', label: 'PKCS#12', ext: '.p12', use: 'Windows、Apple 生态与浏览器导入' },
  { format: 'jks', label: 'JKS', ext: '.jks', use: 'Java 应用、Android 构建' },
  { format: 'base64', label: 'Base64 字符串', ext: '.txt', use: '写入 CI 环境变量' },
];

/** Formats that wrap the private key in a password-protected container. */
export const passwordFormats: ExportFormat[] = ['pkcs12', 'jks'];

/** The shortest export password the server accepts. */
export const MIN_EXPORT_PASSWORD = 6;

const keyUsages: Record<string, string> = {
  digital_signature: '数字签名',
  content_commitment: '不可否认',
  key_encipherment: '密钥加密',
  data_encipherment: '数据加密',
  key_agreement: '密钥协商',
  cert_sign: '签发证书',
  crl_sign: '签发 CRL',
  encipher_only: '仅加密',
  decipher_only: '仅解密',
};

const extKeyUsages: Record<string, string> = {
  any: '任意用途',
  server_auth: '服务器身份验证',
  client_auth: '客户端身份验证',
  code_signing: '代码签名',
  email_protection: '安全电子邮件',
  ipsec_end_system: 'IPsec 端系统',
  ipsec_tunnel: 'IPsec 隧道',
  ipsec_user: 'IPsec 用户',
  time_stamping: '时间戳',
  ocsp_signing: 'OCSP 签名',
  microsoft_sgc: 'Microsoft SGC',
  netscape_sgc: 'Netscape SGC',
  microsoft_commercial_code_signing: 'Microsoft 商业代码签名',
  microsoft_kernel_code_signing: 'Microsoft 内核代码签名',
};

const extensions: Record<string, string> = {
  subject_key_id: '使用者密钥标识符',
  authority_key_id: '颁发机构密钥标识符',
  certificate_policies: '证书策略',
  name_constraints: '名称约束',
  issuer_alt_name: '签发者备用名称',
  policy_constraints: '策略约束',
  inhibit_any_policy: '禁止任意策略',
  freshest_crl: '增量 CRL 分发点',
  subject_info_access: '使用者信息访问',
  tls_feature: 'TLS 特性',
  sct_list: '证书透明度 SCT',
  ct_poison: '证书透明度预证书标记',
  netscape_cert_type: 'Netscape 证书类型',
  netscape_comment: 'Netscape 注释',
};

export const keyUsageLabel = (code: string) => keyUsages[code] ?? code;
export const extKeyUsageLabel = (code: string) => extKeyUsages[code] ?? code;
export const extensionLabel = (name: string | undefined) => (name ? extensions[name] : undefined);

/** 7 天后到期, 已过期, 无到期时间. */
export function expiryText(c: { status: CertStatus; days_left: number }): string {
  if (c.status === 'none') return '无到期时间';
  if (c.status === 'expired') return '已过期';
  return `${c.days_left} 天后到期`;
}

export const channelLabels: Record<string, string> = {
  console: '控制台',
  webhook: 'Webhook',
  email: '邮件',
};

export type CAAlgorithm = NonNullable<CreateCaInputBody['algorithm']>;

/** CA key algorithms in the order the form offers them. */
export const caAlgorithms: { id: CAAlgorithm; label: string }[] = [
  { id: 'ecdsa-p256', label: 'ECDSA P-256' },
  { id: 'ecdsa-p384', label: 'ECDSA P-384' },
  { id: 'rsa-2048', label: 'RSA 2048' },
  { id: 'rsa-3072', label: 'RSA 3072' },
  { id: 'rsa-4096', label: 'RSA 4096' },
];

export const caAlgorithmLabel = (id: string) => caAlgorithms.find((a) => a.id === id)?.label ?? id;

export const caKindLabels: Record<Ca['kind'], string> = {
  root: '根 CA',
  intermediate: '中间 CA',
};

/** Days a CA certificate has left, and whether it is expiring within {30} days. */
export function caExpiry(notAfter: string, now = Date.now()): { status: CertStatus; days: number } {
  const days = Math.floor((Date.parse(notAfter) - now) / 86_400_000);
  return { status: days < 0 ? 'expired' : days <= 30 ? 'expiring' : 'valid', days };
}

export type RevokeReason = NonNullable<RevokeCaInputBody['reason']>;

/** Revocation reasons in the order the form offers them. */
export const revokeReasons: { id: RevokeReason; label: string }[] = [
  { id: 'unspecified', label: '未说明' },
  { id: 'key_compromise', label: '私钥泄露' },
  { id: 'ca_compromise', label: '上级 CA 泄露' },
  { id: 'affiliation_changed', label: '归属变更' },
  { id: 'superseded', label: '已被替换' },
  { id: 'cessation_of_operation', label: '停止使用' },
];

export const revokeReasonLabel = (id: string) => revokeReasons.find((r) => r.id === id)?.label ?? id;

export type Usage = Template['usage'];

/** Template usages in the order the form offers them. */
export const usages: { id: Usage; label: string }[] = [
  { id: 'server', label: '服务端' },
  { id: 'client', label: '客户端' },
  { id: 'both', label: '服务端与客户端' },
];

export const usageLabel = (id: string) => usages.find((u) => u.id === id)?.label ?? id;
