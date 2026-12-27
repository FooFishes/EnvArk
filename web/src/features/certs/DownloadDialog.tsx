import { useMutation } from '@tanstack/react-query';
import { useState } from 'react';
import { exportCertificateMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { CertDetailOutputBody } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { Button, CancelButton, Dialog, Field, Input, Tag, useToast } from '@/ui';
import styles from './Certs.module.css';
import { certFieldError, certFormError } from './errors';
import { type ExportFormat, exportFormats, MIN_EXPORT_PASSWORD, passwordFormats } from './labels';

/** Saves base64 content as a file. */
function saveFile(base64: string, name: string) {
  const bin = atob(base64);
  const data = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) data[i] = bin.charCodeAt(i);
  const url = URL.createObjectURL(new Blob([data]));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

interface Props {
  org: string;
  cert: CertDetailOutputBody;
  /** A past version; the current one when absent. */
  version?: number;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/** 下载证书: a format, an export password for PKCS#12 and JKS, then 下载. */
export function DownloadDialog(props: Props) {
  return props.open ? <DownloadForm {...props} /> : null;
}

function DownloadForm({ org, cert, version, open, onOpenChange }: Props) {
  const toast = useToast();
  const name = cert.certificate.name;
  const project = cert.certificate.project;
  const v = cert.versions.find((x) => x.version === (version ?? cert.current.version)) ?? cert.current;
  const hasCerts = v.status !== 'none';
  const [format, setFormat] = useState<ExportFormat>('pem');
  const [password, setPassword] = useState('');
  const [problem, setProblem] = useState<string>();
  const run = useMutation({
    ...exportCertificateMutation(),
    onSuccess: (data) => {
      saveFile(data.content, data.file_name);
      toast(tr('已下载 {fileName}', { fileName: data.file_name }));
      onOpenChange(false);
    },
  });
  const needsPassword = passwordFormats.includes(format);
  const withKey = v.has_private_key && cert.certificate.can.private_key;
  const passwordError = problem ?? certFieldError(run.error, 'body.password');
  const formError = certFormError(run.error, ['body.password']);

  const submit = () => {
    if (needsPassword && !password) return setProblem(tr('PKCS#12 与 JKS 格式必须设置导出密码'));
    if (needsPassword && password.length < MIN_EXPORT_PASSWORD) return setProblem(tr('导出密码至少 6 位'));
    run.mutate({
      path: { org, project, cert: name },
      body: { format, password: needsPassword ? password : undefined, version: version },
    });
  };

  return (
    <Dialog
      dirty={false}
      open={open}
      onOpenChange={onOpenChange}
      title={tr('下载证书')}
      meta={
        <span className={styles.name}>
          {name}
          {version !== undefined && version !== cert.current.version ? ` v${version}` : ''}
        </span>
      }
      width={540}
      onSubmit={submit}
      summary={formError && <span className={styles.error}>{formError}</span>}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" pending={run.isPending}>
            {tr('下载')}
          </Button>
        </>
      }
    >
      <div className={styles.form}>
        <fieldset className={styles.formats}>
          <legend>{tr('导出格式')}</legend>
          {exportFormats.map((f) => {
            const available = cert.formats.includes(f.format);
            return (
              <label key={f.format} className={styles.format}>
                <input
                  type="radio"
                  name="format"
                  value={f.format}
                  checked={format === f.format}
                  disabled={!available}
                  onChange={() => {
                    setFormat(f.format);
                    setProblem(undefined);
                    run.reset();
                  }}
                />
                <span className={styles.formatText}>
                  <b>
                    {f.label} {f.format !== 'base64' && <span className={styles.caption}>{f.ext}</span>}
                  </b>
                  <span className={styles.caption}>
                    {available ? f.use : tr('没有证书，不能导出为这种格式')}
                  </span>
                </span>
              </label>
            );
          })}
        </fieldset>
        <div className={styles.section}>
          <span className={styles.label}>{tr('导出内容')}</span>
          <span className={styles.tags}>
            {hasCerts && <Tag>{tr('证书')}</Tag>}
            {withKey && <Tag>{tr('私钥')}</Tag>}
            {v.has_private_key && !withKey && <Tag variant="weak">{tr('不含私钥')}</Tag>}
            {hasCerts && v.chain_complete === false && <Tag variant="outline">{tr('缺少中间证书')}</Tag>}
          </span>
          {v.has_private_key && !withKey && (
            <span className={styles.caption}>{tr('只有查看权限时，下载的文件不包含私钥')}</span>
          )}
        </div>
        {needsPassword && (
          <Field
            label={tr('导出密码')}
            hint={tr('PKCS#12 与 JKS 格式必须设置导出密码')}
            error={passwordError}
          >
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                type="password"
                size="lg"
                autoComplete="new-password"
                value={password}
                invalid={invalid}
                aria-describedby={describedBy}
                onChange={(e) => {
                  setPassword(e.target.value);
                  setProblem(undefined);
                  run.reset();
                }}
              />
            )}
          </Field>
        )}
      </div>
    </Dialog>
  );
}
