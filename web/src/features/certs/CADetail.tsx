import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { Download } from 'lucide-react';
import { useId, useState } from 'react';
import {
  deleteCaMutation,
  getCaOptions,
  getCaQueryKey,
  listCasOptions,
  listCasQueryKey,
  revokeCaMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTime, EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, layout, NativeSelect, Tag, useToast } from '@/ui';
import { useCADownload } from './CACertificates';
import { IssuedSection, TemplatesSection } from './CAIssuance';
import { Section } from './CASection';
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

  const downloadCA = useCADownload(org);
  const download = (chain: boolean) => downloadCA(name, chain);

  const confirmDelete = async () => {
    setError(undefined);
    try {
      const done = await guard(tr('删除 CA {name}', { name: c.name }), async () => {
        await remove.mutateAsync({ path: { org, ca: name } });
        qc.removeQueries({ queryKey: getCaQueryKey({ path: { org, ca: name } }) });
        void qc.invalidateQueries({ queryKey: listCasQueryKey({ path: { org } }) });
        if (c.parent) void qc.invalidateQueries({ queryKey: getCaQueryKey({ path: { org, ca: c.parent } }) });
        toast(tr('已删除 CA {name}', { name: c.name }));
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
      const done = await guard(tr('吊销 CA {name}', { name: c.name }), async () => {
        const next = await revoke.mutateAsync({ path: { org, ca: name }, body: { reason } });
        qc.setQueryData(getCaQueryKey({ path: { org, ca: name } }), next);
        void qc.invalidateQueries({ queryKey: listCasQueryKey({ path: { org } }) });
        if (c.parent) void qc.invalidateQueries({ queryKey: getCaQueryKey({ path: { org, ca: c.parent } }) });
        toast(tr('已吊销 CA {name}', { name: c.name }));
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
            <Tag variant="danger">{tr('已吊销')}</Tag>
          ) : (
            <ExpiryMark status={expiry.status} daysLeft={expiry.days} />
          )}
          <span className={layout.spacer} />
          <Button
            variant="secondary"
            icon={<Download size={14} strokeWidth={2.2} />}
            onClick={() => void download(false)}
          >
            {tr('下载证书')}
          </Button>
          {c.parent && (
            <Button variant="secondary" onClick={() => void download(true)}>
              {tr('下载证书链')}
            </Button>
          )}
          {c.manage && !expired && !revoked && (
            <Button variant="secondary" onClick={() => setCreating(true)}>
              {tr('新建中间 CA')}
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
              {tr('吊销')}
            </Button>
          )}
          {c.manage && (
            <Button variant="dangerText" onClick={() => setDeleting(true)}>
              {tr('删除')}
            </Button>
          )}
        </div>
        <Section title={tr('解析项')}>
          <CertItems cert={x} />
        </Section>
        {x.extensions.length > 0 && (
          <Section title={tr('其他扩展')}>
            <dl className={styles.dl}>
              {x.extensions.map((e) => (
                <Extension key={e.oid} ext={e} />
              ))}
            </dl>
          </Section>
        )}
        {c.kind === 'intermediate' && (
          <>
            <TemplatesSection org={org} ca={c} />
            <IssuedSection org={org} ca={c} />
          </>
        )}
        <Section
          title={tr('吊销列表')}
          actions={
            <a className={styles.link} href={`/api/v1${c.crl_path}`} download={`${c.name}.crl`}>
              {tr('下载 CRL')}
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
                    <th scope="col">{tr('名称')}</th>
                    <th scope="col">{tr('类型')}</th>
                    <th scope="col">{tr('原因')}</th>
                    <th scope="col">{tr('吊销')}</th>
                  </tr>
                </thead>
                <tbody>
                  {c.revoked.map((r) => (
                    <tr key={r.serial}>
                      <th scope="row" className={styles.mono}>
                        {r.name}
                      </th>
                      <td>{r.kind === 'ca' ? tr('中间 CA') : tr('证书||one')}</td>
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
        <Section title={tr('下级 CA')}>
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
      <aside className={clsx(layout.island, styles.aside)} aria-label={tr('CA 概况')}>
        <Section title={tr('证书链')}>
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
                    {i === 0 ? tr('本 CA') : i === c.chain.length - 1 ? tr('根 CA') : tr('中间 CA')}
                  </span>
                </span>
              </li>
            ))}
          </ol>
        </Section>
        <Section title={tr('概况')}>
          <dl className={styles.dl}>
            <dt>{tr('密钥算法')}</dt>
            <dd>{caAlgorithmLabel(c.algorithm)}</dd>
            <dt>{tr('私钥')}</dt>
            <dd>{tr('用组织密钥加密保存，不能下载')}</dd>
            <dt>{tr('说明')}</dt>
            <dd className={c.description ? undefined : styles.none}>{c.description || EMPTY}</dd>
            {c.revocation && (
              <>
                <dt>{tr('吊销')}</dt>
                <dd>
                  {dateTime(c.revocation.revoked_at)}{' '}
                  <span className={styles.caption}>{c.revocation.revoked_by}</span>
                </dd>
                <dt>{tr('吊销原因')}</dt>
                <dd>{revokeReasonLabel(c.revocation.reason)}</dd>
              </>
            )}
            <dt>{tr('创建')}</dt>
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
            title={tr('吊销 CA {name}？', { name: c.name })}
            description={tr(
              '吊销后不能撤销，{parent} 的吊销列表立即列出这个 CA，它签发的证书都不再受信任。',
              { parent: c.parent },
            )}
            confirmLabel={tr('吊销')}
            danger
            confirmName={c.name}
            pending={revoke.isPending}
            error={error}
            onConfirm={() => void confirmRevoke()}
          >
            <div className={styles.fieldRow}>
              <label className={styles.label} htmlFor={reasonId}>
                {tr('吊销原因')}
              </label>
              <NativeSelect
                id={reasonId}
                value={reason}
                onChange={(e) => setReason(e.target.value as RevokeReason)}
              >
                {revokeReasons.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.label}
                  </option>
                ))}
              </NativeSelect>
            </div>
          </ConfirmDialog>
          <ConfirmDialog
            open={deleting}
            onOpenChange={(o) => {
              if (!o) setError(undefined);
              setDeleting(o);
            }}
            title={tr('删除 CA {name}？', { name: c.name })}
            description={
              c.children.length > 0
                ? tr('先删除下级 CA：{children}。', { children: c.children.join(tr('、')) })
                : tr('CA 私钥随之销毁，已签发的证书仍然有效，直到各自到期。')
            }
            confirmLabel={tr('删除')}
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
