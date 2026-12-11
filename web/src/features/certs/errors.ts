import { ApiError } from '@/api/client';
import { errorMessage, messageFor } from '@/lib/errors';

/** Messages for the error codes of 证书; other codes use the shared table. */
const messages: Record<string, string> = {
  cert_unreadable: '无法识别文件内容',
  cert_unsupported: '不支持这种文件格式',
  cert_password_required: '文件已加密，需要文件密码',
  cert_password_incorrect: '文件密码不正确',
  cert_key_password_required: '私钥单独加密，需要私钥密码',
  cert_key_password_incorrect: '私钥密码不正确',
  cert_key_mismatch: '私钥与证书不匹配',
  cert_multiple_keys: '文件中有多个私钥，每张证书只能保存一个',
  cert_key_present: '证书文件已包含私钥',
  cert_empty: '文件为空',
  file_too_large: '文件超过 1 MiB',
  invalid_name: '仅限小写字母、数字与连字符（-），最长 63 位',
  name_taken: '名称已被占用',
  format_unavailable: '这份文件没有证书，只能导出为 PEM 或 Base64',
  export_password_required: 'PKCS#12 与 JKS 格式必须设置导出密码',
  export_password_too_short: '导出密码至少 6 位',
  export_password_invalid: '导出密码只能包含可打印字符',
  forbidden: '无权执行此操作',
};

export function certMessage(code: string): string {
  return messages[code] ?? messageFor(code);
}

/** The message for one field of a failed request. */
export function certFieldError(err: unknown, location: string): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const f = err.field(location);
  return f ? certMessage(f.code) : undefined;
}

/** The message for a failed request that no field shows. */
export function certFormError(err: unknown, shown: string[]): string | undefined {
  if (!err) return undefined;
  if (err instanceof ApiError) {
    if (err.fields.some((f) => shown.includes(f.location))) return undefined;
    const first = err.fields[0];
    if (err.code === 'validation_failed' && first) return certMessage(first.code);
    return certMessage(err.code);
  }
  return errorMessage(err);
}
