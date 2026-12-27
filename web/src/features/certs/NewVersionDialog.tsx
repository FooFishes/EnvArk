import { useMutation, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import {
  createCertificateVersionMutation,
  getCertificateQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { CertDetailOutputBody, CertDetails, CertInspection } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import { Button, CancelButton, Dialog, layout, Tag, useToast } from '@/ui';
import { invalidateCerts } from './access';
import { shortDate } from './CertList';
import styles from './Certs.module.css';
import { chainText, ParseResult, UploadFields, uploadErrors, useUpload } from './UploadFields';

interface Props {
  org: string;
  cert: CertDetailOutputBody;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/** 上传新版本: a new file for the certificate, compared item by item with the current version. */
export function NewVersionDialog(props: Props) {
  return props.open ? <NewVersionForm {...props} /> : null;
}

interface Row {
  label: string;
  current: string;
  next: string;
}

function values(d: CertDetails, notAfter: string | undefined) {
  const leaf = d.certificates[0];
  return {
    主题: leaf?.subject.text || EMPTY,
    签发者: leaf?.issuer.text || EMPTY,
    到期时间: notAfter ? shortDate(notAfter) : tr('无到期时间'),
    SAN: leaf
      ? [...leaf.san.dns, ...leaf.san.ip, ...leaf.san.email, ...leaf.san.uri].join(tr('、')) || EMPTY
      : EMPTY,
    公钥: leaf?.public_key ?? d.private_key?.algorithm ?? EMPTY,
    证书链: chainText(d),
    私钥: d.private_key ? tr('已包含') : tr('未包含'),
  };
}

export function compareRows(cert: CertDetailOutputBody, next: CertInspection): Row[] {
  const a = values(cert.details, cert.current.not_after);
  const b = values(next.details, next.not_after);
  return (Object.keys(a) as (keyof typeof a)[]).map((label) => ({
    label,
    current: a[label],
    next: b[label],
  }));
}

function NewVersionForm({ org, cert, open, onOpenChange }: Props) {
  const qc = useQueryClient();
  const toast = useToast();
  const name = cert.certificate.name;
  const project = cert.certificate.project;
  const upload = useUpload(org, project);
  const save = useMutation({
    ...createCertificateVersionMutation(),
    onSuccess: async (data) => {
      qc.setQueryData(getCertificateQueryKey({ path: { org, project, cert: name } }), data);
      await invalidateCerts(qc, org, { project, name });
      toast(tr('已上传 v{version}', { version: data.current.version }));
      onOpenChange(false);
    },
  });
  const result = upload.result;
  const rows = result ? compareRows(cert, result) : [];
  const differing = rows.filter((r) => r.current !== r.next).length;
  const errors = uploadErrors(upload, save.error);
  const nextVersion = Math.max(...cert.versions.map((v) => v.version)) + 1;

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('上传新版本')}
      meta={<span className={styles.name}>{name}</span>}
      width={760}
      onSubmit={() =>
        upload.body && result && save.mutate({ path: { org, project, cert: name }, body: upload.body })
      }
      summary={errors.form && <span className={styles.error}>{errors.form}</span>}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button
            type="submit"
            variant="primary"
            size="lg"
            disabled={!upload.body || !result}
            pending={save.isPending}
          >
            {tr('保存')}
          </Button>
        </>
      }
    >
      <div className={styles.form}>
        <UploadFields upload={upload} submitError={save.error} />
        {upload.checking && <p className={styles.caption}>{tr('正在解析…')}</p>}
        {result && (
          <>
            <ParseResult result={result} />
            <div className={styles.resultHead}>
              {tr('与当前版本对比')}
              <Tag variant={differing ? 'outline' : 'weak'}>
                {differing ? tr('{differing} 项不同', { differing }) : tr('没有不同')}
              </Tag>
            </div>
            <div className={layout.scroll}>
              <table className={clsx(layout.table, layout.dense, styles.compare)}>
                <thead>
                  <tr>
                    <th scope="col">{tr('解析项')}</th>
                    <th scope="col">{tr('当前版本 v{version}', { version: cert.current.version })}</th>
                    <th scope="col">{tr('新版本 v{nextVersion}', { nextVersion })}</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r) => {
                    const changed = r.current !== r.next;
                    return (
                      <tr key={r.label}>
                        <th scope="row">{r.label}</th>
                        <td className={clsx(changed && styles.changed)}>{r.current}</td>
                        <td className={clsx(changed && styles.changed)}>{r.next}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </>
        )}
      </div>
    </Dialog>
  );
}
