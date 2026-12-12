import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { Download } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import {
  deleteCaMutation,
  getCaOptions,
  getCaQueryKey,
  listCasOptions,
  listCasQueryKey,
  revokeCaMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { getCaCertificate } from '@/api/gen/sdk.gen';
import { useReauth } from '@/features/project/Reauth';
import { errorMessage } from '@/lib/errors';
import { dateTime, EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, layout, Tag, useToast } from '@/ui';
import { CertItems, Extension } from './CertDetail';
import styles from './Certs.module.css';
import { ExpiryMark } from './ExpiryMark';
import {
  caAlgorithmLabel,
  caExpiry,
  caKindLabels,
  type RevokeReason,
  revokeReasonLabel,
  revokeReasons,
} from './labels';
import { NewCADialog } from './NewCADialog';

/** Saves text as a file through a temporary link. */
function save(text: string, fileName: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'application/x-x509-ca-cert' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = fileName;
  a.click();
  URL.revokeObjectURL(url);
}

/** A CA: its certificate, its place in the tree, and the CAs it signed. */
export function CADetail({ org, name }: { org: string; name: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const { data: c } = useSuspenseQuery(getCaOptions({ path: { org, ca: name } }));
  const { data: list } = useQuery({ ...listCasOptions({ path: { org } }), enabled: c.manage });
  const [deleting, setDeleting] = useState(false);
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState(false);
  const [reason, setReason] = useState<RevokeReason>('unspecified');
  const [error, setError] = useState<string>();
  const { guard, dialog } = useReauth();
  const remove = useMutation(deleteCaMutation());
  const revoke = useMutation(revokeCaMutation());
  const reasonId = useId();
  const expiry = caExpiry(c.not_after);
  const expired = expiry.status === 'expired';
  const revoked = Boolean(c.revocation);

  const download = async (chain: boolean) => {
    try {
      const { data } = await getCaCertificate({
        path: { org, ca: name },
        query: { chain },
        throwOnError: true,
      });
      save(data.pem, data.file_name);
    } catch (err) {
      toast(errorMessage(err));
    }
  };

  const confirmDelete = async () => {
    setError(undefined);
    try {
      const done = await guard(`删除 CA ${c.name}`, async () => {
        await remove.mutateAsync({ path: { org, ca: name } });
        qc.removeQueries({ queryKey: getCaQueryKey({ path: { org, ca: name } }) });
        void qc.invalidateQueries({ queryKey: listCasQueryKey({ path: { org } }) });
        if (c.parent) void qc.invalidateQueries({ queryKey: getCaQueryKey({ path: { org, ca: c.parent } }) });
        toast(`已删除 CA ${c.name}`);
        void navigate({ to: '/o/$org/ca', params: { org } });
      });
      if (!done) setDeleting(false);
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  const confirmRevoke = async () => {
    setError(undefined);
    try {
      const done = await guard(`吊销 CA ${c.name}`, async () => {
        const next = await revoke.mutateAsync({ path: { org, ca: name }, body: { reason } });
        qc.setQueryData(getCaQueryKey({ path: { org, ca: name } }), next);
        void qc.invalidateQueries({ queryKey: listCasQueryKey({ path: { org } }) });
        if (c.parent) void qc.invalidateQueries({ queryKey: getCaQueryKey({ path: { org, ca: c.parent } }) });
        toast(`已吊销 CA ${c.name}`);
        setRevoking(false);
      });
      if (!done) setRevoking(false);
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  const x = c.certificate;
  return (
    <div className={styles.page}>
      <section className={clsx(layout.island, styles.main)} aria-label={c.name} data-surface>
        <div className={styles.head}>
          <h1 className={styles.title}>{c.name}</h1>
          <Tag variant="outline">{caKindLabels[c.kind]}</Tag>
          {revoked ? (
            <Tag variant="danger">已吊销</Tag>
          ) : (
            <ExpiryMark status={expiry.status} daysLeft={expiry.days} />
          )}
          <span className={layout.spacer} />
          <Button
            variant="secondary"
            icon={<Download size={14} strokeWidth={2.2} />}
            onClick={() => void download(false)}
          >
            下载证书
          </Button>
          {c.parent && (
            <Button variant="secondary" onClick={() => void download(true)}>
              下载证书链
            </Button>
          )}
          {c.manage && !expired && !revoked && (
            <Button variant="secondary" onClick={() => setCreating(true)}>
              新建中间 CA
            </Button>
          )}
          {c.manage && c.parent && !revoked && (
            <Button
              variant="dangerText"
              onClick={() => {
                setReason('unspecified');
                setRevoking(true);
              }}
            >
              吊销
            </Button>
          )}
          {c.manage && (
            <Button variant="dangerText" onClick={() => setDeleting(true)}>
              删除
            </Button>
          )}
        </div>

        <Section title="解析项">
          <CertItems cert={x} />
        </Section>

        {x.extensions.length > 0 && (
          <Section title="其他扩展">
            <dl className={styles.dl}>
              {x.extensions.map((e) => (
                <Extension key={e.oid} ext={e} />
              ))}
            </dl>
          </Section>
        )}

        <Section
          title="吊销列表"
          actions={
            <a className={styles.link} href={`/api/v1${c.crl_path}`} download={`${c.name}.crl`}>
              下载 CRL
            </a>
          }
        >
          {c.revoked.length === 0 ? (
            <span className={styles.none}>{EMPTY}</span>
          ) : (
            <div className={styles.scroll}>
              <table className={clsx(layout.table, layout.dense)}>
                <thead>
                  <tr>
                    <th scope="col">名称</th>
                    <th scope="col">类型</th>
                    <th scope="col">原因</th>
                    <th scope="col">吊销</th>
                  </tr>
                </thead>
                <tbody>
                  {c.revoked.map((r) => (
                    <tr key={r.serial}>
                      <th scope="row" className={styles.mono}>
                        {r.name}
                      </th>
                      <td>{r.kind === 'ca' ? '中间 CA' : '证书'}</td>
                      <td>{revokeReasonLabel(r.reason)}</td>
                      <td>
                        {dateTime(r.revoked_at)} <span className={styles.caption}>{r.revoked_by}</span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Section>

        <Section title="下级 CA">
          {c.children.length === 0 ? (
            <span className={styles.none}>{EMPTY}</span>
          ) : (
            <ul className={styles.rows}>
              {c.children.map((child) => (
                <li key={child}>
                  <Link
                    to="/o/$org/ca/$ca"
                    params={{ org, ca: child }}
                    className={clsx(styles.link, styles.mono)}
                  >
                    {child}
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </Section>
      </section>

      <aside className={clsx(layout.island, styles.aside)} aria-label="CA 概况">
        <Section title="证书链">
          <ol className={styles.chain}>
            {c.chain.map((n, i) => (
              <li key={n} className={styles.chainCard}>
                <span className={styles.chainIndex}>{i + 1}</span>
                <span className={styles.chainText}>
                  {i === 0 ? (
                    <span className={styles.mono}>{n}</span>
                  ) : (
                    <Link
                      to="/o/$org/ca/$ca"
                      params={{ org, ca: n }}
                      className={clsx(styles.link, styles.mono)}
                    >
                      {n}
                    </Link>
                  )}
                  <span className={styles.caption}>
                    {i === 0 ? '本 CA' : i === c.chain.length - 1 ? '根 CA' : '中间 CA'}
                  </span>
                </span>
              </li>
            ))}
          </ol>
        </Section>
        <Section title="概况">
          <dl className={styles.dl}>
            <dt>密钥算法</dt>
            <dd>{caAlgorithmLabel(c.algorithm)}</dd>
            <dt>私钥</dt>
            <dd>用组织密钥加密保存，不能下载</dd>
            <dt>说明</dt>
            <dd className={c.description ? undefined : styles.none}>{c.description || EMPTY}</dd>
            {c.revocation && (
              <>
                <dt>吊销</dt>
                <dd>
                  {dateTime(c.revocation.revoked_at)}{' '}
                  <span className={styles.caption}>{c.revocation.revoked_by}</span>
                </dd>
                <dt>吊销原因</dt>
                <dd>{revokeReasonLabel(c.revocation.reason)}</dd>
              </>
            )}
            <dt>创建</dt>
            <dd>
              {dateTime(c.created_at)} <span className={styles.caption}>{c.created_by}</span>
            </dd>
          </dl>
        </Section>
      </aside>

      {c.manage && (
        <>
          <NewCADialog
            org={org}
            cas={list?.cas ?? []}
            parent={c.name}
            open={creating}
            onOpenChange={setCreating}
            onCreated={(ca) => void navigate({ to: '/o/$org/ca/$ca', params: { org, ca } })}
          />
          <ConfirmDialog
            open={revoking}
            onOpenChange={(o) => {
              if (!o) setError(undefined);
              setRevoking(o);
            }}
            title={`吊销 CA ${c.name}？`}
            description={`吊销后不能撤销，${c.parent} 的吊销列表立即列出这个 CA，它签发的证书都不再受信任。`}
            confirmLabel="吊销"
            danger
            confirmName={c.name}
            pending={revoke.isPending}
            error={error}
            onConfirm={() => void confirmRevoke()}
          >
            <div className={styles.fieldRow}>
              <label className={styles.label} htmlFor={reasonId}>
                吊销原因
              </label>
              <select
                id={reasonId}
                className={styles.select}
                value={reason}
                onChange={(e) => setReason(e.target.value as RevokeReason)}
              >
                {revokeReasons.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.label}
                  </option>
                ))}
              </select>
            </div>
          </ConfirmDialog>
          <ConfirmDialog
            open={deleting}
            onOpenChange={(o) => {
              if (!o) setError(undefined);
              setDeleting(o);
            }}
            title={`删除 CA ${c.name}？`}
            description={
              c.children.length > 0
                ? `先删除下级 CA：${c.children.join('、')}。`
                : 'CA 私钥随之销毁，已签发的证书仍然有效，直到各自到期。'
            }
            confirmLabel="删除"
            confirmDisabled={c.children.length > 0}
            danger
            confirmName={c.children.length > 0 ? undefined : c.name}
            pending={remove.isPending}
            error={error}
            onConfirm={() => void confirmDelete()}
          />
        </>
      )}
      {dialog}
    </div>
  );
}

function Section({ title, actions, children }: { title: string; actions?: ReactNode; children: ReactNode }) {
  const id = useId();
  return (
    <section className={styles.section} aria-labelledby={id}>
      <div className={styles.sectionHead}>
        <h2 id={id} className={layout.sectionLabel}>
          {title}
        </h2>
        <span className={layout.spacer} />
        {actions}
      </div>
      {children}
    </section>
  );
}
