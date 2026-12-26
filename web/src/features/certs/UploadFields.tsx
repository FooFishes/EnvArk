import { useMutation } from '@tanstack/react-query';
import { useEffect, useId, useRef, useState } from 'react';
import { inspectCertificateMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { CertDetails, CertInspection, CertUploadBody } from '@/api/gen/types.gen';
import { useDebounced } from '@/features/members/ui';
import { tr } from '@/i18n';
import { bytes, EMPTY } from '@/lib/format';
import { Button, Field, Input, Tag } from '@/ui';
import { shortDate } from './CertList';
import styles from './Certs.module.css';
import { certFieldError, certFormError } from './errors';
import { expiryText, extKeyUsageLabel } from './labels';

/** Files the upload accepts; the server reads the content, not the extension. */
const ACCEPT = '.pem,.crt,.cer,.der,.p12,.pfx,.jks,.keystore,.p8,.key,.txt';

/** The largest file the server takes. */
export const MAX_FILE = 1024 * 1024;

interface Picked {
  name: string;
  size: number;
  base64: string;
}

function readBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => {
      const url = String(r.result);
      resolve(url.slice(url.indexOf(',') + 1));
    };
    r.onerror = () => reject(r.error);
    r.readAsDataURL(file);
  });
}

/** A certificate name proposed from a file name: api.example.com.pem → api-example-com. */
export function nameFromFile(fileName: string): string {
  return fileName
    .replace(/\.(pem|crt|cer|der|p12|pfx|jks|keystore|p8|key|txt)$/i, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 63)
    .replace(/-+$/, '');
}

/** The files and passwords of an upload, checked by the server as they change. */
/** The picked files and their parse result, inspected as the project's upload. */
export function useUpload(org: string, project: string) {
  const [file, setFile] = useState<Picked | null>(null);
  const [keyFile, setKeyFile] = useState<Picked | null>(null);
  const [password, setPassword] = useState('');
  const [keyPassword, setKeyPassword] = useState('');
  const [tooLarge, setTooLarge] = useState<'file' | 'key_file' | null>(null);
  const settledPassword = useDebounced(password, 350);
  const settledKeyPassword = useDebounced(keyPassword, 350);
  const inspect = useMutation(inspectCertificateMutation());
  const { mutate, reset } = inspect;

  const body: CertUploadBody | null = file
    ? {
        file: file.base64,
        file_name: file.name,
        password: password || undefined,
        key_file: keyFile?.base64,
        key_password: keyPassword || undefined,
      }
    : null;

  useEffect(() => {
    if (!file) {
      reset();
      return;
    }
    mutate({
      path: { org, project },
      body: {
        file: file.base64,
        file_name: file.name,
        password: settledPassword || undefined,
        key_file: keyFile?.base64,
        key_password: settledKeyPassword || undefined,
      },
    });
  }, [org, project, file, keyFile, settledPassword, settledKeyPassword, mutate, reset]);

  const pick = async (which: 'file' | 'key_file', f: File | undefined) => {
    if (!f) return;
    if (f.size > MAX_FILE) {
      setTooLarge(which);
      return;
    }
    setTooLarge(null);
    const picked = { name: f.name, size: f.size, base64: await readBase64(f) };
    if (which === 'file') {
      setFile(picked);
      setKeyFile(null);
    } else setKeyFile(picked);
  };

  // While the password is being typed, the last answer is stale.
  const settled = password === settledPassword && keyPassword === settledKeyPassword && !inspect.isPending;
  return {
    file,
    keyFile,
    password,
    keyPassword,
    setPassword,
    setKeyPassword,
    tooLarge,
    pick,
    clearKeyFile: () => setKeyFile(null),
    body,
    result: settled && !inspect.error ? inspect.data : undefined,
    error: inspect.error,
    checking: Boolean(file) && !settled,
  };
}

export type Upload = ReturnType<typeof useUpload>;

/** Errors of an upload request (inspect, create or new version) by field. */
export function uploadErrors(u: Upload, submitError: unknown) {
  const err = submitError ?? u.error;
  const at = (f: string) => certFieldError(err, `body.${f}`);
  return {
    file: u.tooLarge === 'file' ? tr('文件超过 1 MiB') : at('file'),
    password: at('password'),
    keyFile: u.tooLarge === 'key_file' ? tr('文件超过 1 MiB') : at('key_file'),
    keyPassword: at('key_password'),
    form: certFormError(err, [
      'body.file',
      'body.password',
      'body.key_file',
      'body.key_password',
      'body.name',
    ]),
  };
}

const passwordCodes = ['cert_password_required', 'cert_password_incorrect'];
const keyPasswordCodes = ['cert_key_password_required', 'cert_key_password_incorrect'];

function hasCode(err: unknown, codes: string[]): boolean {
  const fields = (err as { fields?: { code: string }[] } | null)?.fields ?? [];
  return fields.some((f) => codes.includes(f.code));
}

/** The file row, the file password and, when needed, a separate key file and its password. */
export function UploadFields({ upload: u, submitError }: { upload: Upload; submitError?: unknown }) {
  const fileInput = useRef<HTMLInputElement>(null);
  const keyInput = useRef<HTMLInputElement>(null);
  const fileId = useId();
  const errors = uploadErrors(u, submitError);
  const encrypted = Boolean(u.password) || hasCode(u.error, passwordCodes);
  const needsKeyPassword = Boolean(u.keyPassword) || hasCode(u.error ?? submitError, keyPasswordCodes);
  const canAddKey =
    u.result !== undefined && u.result.details.certificates.length > 0 && !u.result.details.private_key;

  return (
    <>
      <div className={styles.section}>
        <label className={styles.label} htmlFor={fileId}>
          {tr('文件')}
        </label>
        <input
          ref={fileInput}
          id={fileId}
          type="file"
          accept={ACCEPT}
          className="sr-only"
          aria-describedby={errors.file ? `${fileId}-error` : undefined}
          onChange={(e) => void u.pick('file', e.target.files?.[0])}
        />
        {u.file ? (
          <div className={styles.fileRow}>
            <span className={styles.fileName}>{u.file.name}</span>
            <span className={styles.caption}>{bytes(u.file.size)}</span>
            {encrypted && <Tag variant="outline">{tr('已加密')}</Tag>}
            <span style={{ flex: 1 }} />
            <Button size="sm" onClick={() => fileInput.current?.click()}>
              {tr('更换文件')}
            </Button>
          </div>
        ) : (
          <div className={styles.fileRow}>
            <span className={styles.caption}>
              {tr('PEM、DER、PKCS#12、JKS、.p8 或证书链文件，不超过 1 MiB')}
            </span>
            <span style={{ flex: 1 }} />
            <Button size="sm" variant="secondary" onClick={() => fileInput.current?.click()}>
              {tr('选择文件')}
            </Button>
          </div>
        )}
        {errors.file && (
          <p id={`${fileId}-error`} className={styles.error}>
            {errors.file}
          </p>
        )}
      </div>
      {u.file && (
        <Field
          label={tr('文件密码')}
          hint={tr('PKCS#12、JKS 与加密的私钥需要；其他文件留空')}
          error={errors.password}
        >
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              type="password"
              size="lg"
              autoComplete="off"
              value={u.password}
              invalid={invalid}
              aria-describedby={describedBy}
              onChange={(e) => u.setPassword(e.target.value)}
            />
          )}
        </Field>
      )}
      {(canAddKey || u.keyFile || errors.keyFile) && (
        <div className={styles.section}>
          <span className={styles.label}>{tr('私钥文件')}</span>
          <input
            ref={keyInput}
            type="file"
            accept=".pem,.key,.der,.p8"
            className="sr-only"
            aria-label={tr('私钥文件')}
            onChange={(e) => void u.pick('key_file', e.target.files?.[0])}
          />
          <div className={styles.fileRow}>
            {u.keyFile ? (
              <>
                <span className={styles.fileName}>{u.keyFile.name}</span>
                <span className={styles.caption}>{bytes(u.keyFile.size)}</span>
              </>
            ) : (
              <span className={styles.caption}>{tr('证书文件不含私钥时，可以另选私钥文件')}</span>
            )}
            <span style={{ flex: 1 }} />
            {u.keyFile && (
              <Button size="sm" onClick={u.clearKeyFile}>
                {tr('移除')}
              </Button>
            )}
            <Button size="sm" variant="secondary" onClick={() => keyInput.current?.click()}>
              {u.keyFile ? tr('更换文件') : tr('选择私钥文件')}
            </Button>
          </div>
          {errors.keyFile && <p className={styles.error}>{errors.keyFile}</p>}
        </div>
      )}
      {needsKeyPassword && (
        <Field label={tr('私钥密码')} hint={tr('私钥单独加密时需要')} error={errors.keyPassword}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              type="password"
              size="lg"
              autoComplete="off"
              value={u.keyPassword}
              invalid={invalid}
              aria-describedby={describedBy}
              onChange={(e) => u.setKeyPassword(e.target.value)}
            />
          )}
        </Field>
      )}
    </>
  );
}

/** 证书链完整（2 张） or 证书链不完整 with the missing issuer. */
export function chainText(d: CertDetails): string {
  if (d.certificates.length === 0) return tr('没有证书');
  return d.chain_complete
    ? tr('证书链完整（{chainLength} 张）', { chainLength: d.chain_length })
    : tr('证书链不完整');
}

/** 解析结果: what the server read from the file, private key content never shown. */
export function ParseResult({ result, title = tr('解析结果') }: { result: CertInspection; title?: string }) {
  const d = result.details;
  const leaf = d.certificates[0];
  return (
    <section className={styles.result} aria-label={title}>
      <div className={styles.resultHead}>
        {title}
        {leaf ? (
          <Tag variant={d.chain_complete ? 'default' : 'outline'}>{chainText(d)}</Tag>
        ) : (
          <Tag variant="outline">{tr('仅私钥')}</Tag>
        )}
      </div>
      <dl className={styles.dl}>
        {leaf ? (
          <>
            <dt>{tr('主题')}</dt>
            <dd className={styles.mono}>{leaf.subject.text || EMPTY}</dd>
            <dt>{tr('签发者')}</dt>
            <dd className={styles.mono}>{leaf.issuer.text || EMPTY}</dd>
            <dt>{tr('有效期')}</dt>
            <dd>
              {tr('{notBefore} 至 {notAfter}', {
                notBefore: shortDate(leaf.not_before),
                notAfter: shortDate(leaf.not_after),
              })}
              <span className={styles.caption}>{expiryText(result)}</span>
            </dd>
            <dt>{tr('公钥')}</dt>
            <dd>{leaf.public_key}</dd>
            <dt>{tr('扩展密钥用途')}</dt>
            <dd>
              {leaf.ext_key_usage.length ? leaf.ext_key_usage.map(extKeyUsageLabel).join(tr('、')) : EMPTY}
            </dd>
            {!d.chain_complete && d.missing_issuer && (
              <>
                <dt>{tr('缺少的签发者')}</dt>
                <dd className={styles.mono}>{d.missing_issuer.text}</dd>
              </>
            )}
          </>
        ) : (
          <>
            <dt>{tr('内容')}</dt>
            <dd>{tr('私钥，没有证书，不计算到期时间')}</dd>
          </>
        )}
        <dt>{tr('私钥')}</dt>
        <dd>
          {d.private_key
            ? tr('已包含（{algorithm}），不显示内容', { algorithm: d.private_key.algorithm })
            : tr('未包含')}
        </dd>
      </dl>
    </section>
  );
}
