import { useMutation, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { useId, useState } from 'react';
import {
  deleteCertTemplateMutation,
  getCaQueryKey,
  listCasQueryKey,
  revokeIssuedCertificateMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { CaDetailOutputBody, IssuedCertificate, Template } from '@/api/gen/types.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTime, EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, layout, NativeSelect, Tag, useToast } from '@/ui';
import { Section } from './CASection';
import { shortDate } from './CertList';
import styles from './Certs.module.css';
import { ExpiryMark } from './ExpiryMark';
import { caExpiry, type RevokeReason, revokeReasons, usageLabel } from './labels';
import { TemplateDialog } from './TemplateDialog';

/** 签发模板 of an intermediate CA: what each allows, and who may change them. */
export function TemplatesSection({ org, ca }: { org: string; ca: CaDetailOutputBody }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [editing, setEditing] = useState<Template | 'new' | null>(null);
  const [deleting, setDeleting] = useState<Template | null>(null);
  const remove = useMutation(deleteCertTemplateMutation());
  const usable = !ca.revocation && Date.parse(ca.not_after) > Date.now();

  return (
    <Section
      title={tr('签发模板')}
      actions={
        ca.manage &&
        usable && (
          <Button size="sm" onClick={() => setEditing('new')}>
            {tr('新建模板')}
          </Button>
        )
      }
    >
      {ca.templates.length === 0 ? (
        <span className={styles.none}>{EMPTY}</span>
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, layout.dense)}>
            <thead>
              <tr>
                <th scope="col">{tr('名称')}</th>
                <th scope="col">{tr('项目')}</th>
                <th scope="col">{tr('允许的域名与 IP 段')}</th>
                <th scope="col">{tr('密钥用途')}</th>
                <th scope="col">{tr('最长有效期')}</th>
                {ca.manage && (
                  <th scope="col">
                    <span className="sr-only">{tr('操作')}</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {ca.templates.map((t) => (
                <tr key={`${t.project}/${t.name}`}>
                  <th scope="row" className={styles.mono}>
                    {t.name}
                  </th>
                  <td>{t.project}</td>
                  <td className={styles.mono}>{[...t.domains, ...t.ip_ranges].join(tr('、'))}</td>
                  <td>{usageLabel(t.usage)}</td>
                  <td>{tr('{maxDays} 天', { maxDays: t.max_days })}</td>
                  {ca.manage && (
                    <td className={styles.rowActions}>
                      <Button
                        size="sm"
                        aria-label={tr('编辑 {name}', { name: t.name })}
                        onClick={() => setEditing(t)}
                      >
                        {tr('编辑')}
                      </Button>
                      <Button
                        size="sm"
                        variant="dangerText"
                        aria-label={tr('删除 {name}', { name: t.name })}
                        onClick={() => {
                          remove.reset();
                          setDeleting(t);
                        }}
                      >
                        {tr('删除')}
                      </Button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {ca.manage && (
        <>
          <TemplateDialog
            org={org}
            ca={ca.name}
            template={editing === 'new' ? undefined : (editing ?? undefined)}
            open={editing !== null}
            onOpenChange={(o) => !o && setEditing(null)}
          />
          <ConfirmDialog
            open={deleting !== null}
            onOpenChange={(o) => !o && setDeleting(null)}
            title={tr('删除签发模板 {name}？', { name: deleting?.name ?? '' })}
            description={tr('之后不能再按这个模板申请证书，已签发的证书仍然有效，直到各自到期。')}
            confirmLabel={tr('删除')}
            danger
            pending={remove.isPending}
            error={remove.error ? errorMessage(remove.error) : undefined}
            onConfirm={() => {
              if (!deleting) return;
              remove.mutate(
                { path: { org, project: deleting.project, template: deleting.name } },
                {
                  onSuccess: () => {
                    void qc.invalidateQueries({ queryKey: getCaQueryKey({ path: { org, ca: ca.name } }) });
                    void qc.invalidateQueries({ queryKey: listCasQueryKey({ path: { org } }) });
                    toast(tr('已删除签发模板 {name}', { name: deleting.name }));
                    setDeleting(null);
                  },
                },
              );
            }}
          />
        </>
      )}
    </Section>
  );
}

/** 已签发证书: the latest certificates the CA issued, each revocable. */
export function IssuedSection({ org, ca }: { org: string; ca: CaDetailOutputBody }) {
  const qc = useQueryClient();
  const toast = useToast();
  const reasonId = useId();
  const [revoking, setRevoking] = useState<IssuedCertificate | null>(null);
  const [reason, setReason] = useState<RevokeReason>('unspecified');
  const [error, setError] = useState<string>();
  const { guard, dialog } = useReauth();
  const revoke = useMutation(revokeIssuedCertificateMutation());

  const confirm = async () => {
    if (!revoking) return;
    setError(undefined);
    try {
      const done = await guard(
        tr('吊销证书 {commonName}', { commonName: revoking.common_name }),
        async () => {
          await revoke.mutateAsync({ path: { org, ca: ca.name, serial: revoking.serial }, body: { reason } });
          await qc.invalidateQueries({ queryKey: getCaQueryKey({ path: { org, ca: ca.name } }) });
          toast(tr('已吊销证书 {commonName}', { commonName: revoking.common_name }));
          setRevoking(null);
        },
      );
      if (!done) setRevoking(null);
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  const more = ca.issued_total > ca.issued.length;
  const list = useList(ca.issued, (c) => [c.common_name, c.serial, c.template, c.project], 'issued');
  return (
    <Section title={tr('已签发证书')}>
      {ca.issued.length === 0 ? (
        <span className={styles.none}>{EMPTY}</span>
      ) : (
        <>
          <ListSearch label={tr('搜索已签发证书')} value={list.q} onChange={list.setQuery} />
          <div className={styles.scroll}>
            <table className={clsx(layout.table, layout.dense)}>
              <thead>
                <tr>
                  <th scope="col">{tr('通用名称')}</th>
                  <th scope="col">{tr('序列号')}</th>
                  <th scope="col">{tr('模板')}</th>
                  <th scope="col">{tr('签发')}</th>
                  <th scope="col">{tr('到期时间')}</th>
                  <th scope="col">{tr('到期标记')}</th>
                  {ca.manage && (
                    <th scope="col">
                      <span className="sr-only">{tr('操作')}</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {list.rows.map((c) => {
                  const e = caExpiry(c.not_after);
                  return (
                    <tr key={c.serial}>
                      <th scope="row" className={styles.mono}>
                        {c.common_name}
                      </th>
                      <td className={clsx(styles.mono, styles.ellipsis)} title={c.serial}>
                        {c.serial.slice(0, 12)}…
                      </td>
                      <td>
                        {c.project ? `${c.project}/` : ''}
                        {c.template}
                      </td>
                      <td>
                        {dateTime(c.issued_at)} <span className={styles.caption}>{c.issued_by}</span>
                      </td>
                      <td>{shortDate(c.not_after)}</td>
                      <td>
                        {c.revoked_at ? (
                          <Tag variant="danger">{tr('已吊销')}</Tag>
                        ) : (
                          <ExpiryMark status={e.status} daysLeft={e.days} />
                        )}
                      </td>
                      {ca.manage && (
                        <td className={styles.rowActions}>
                          {!c.revoked_at && e.status !== 'expired' && (
                            <Button
                              size="sm"
                              variant="dangerText"
                              aria-label={tr('吊销 {commonName}', { commonName: c.common_name })}
                              onClick={() => {
                                setReason('unspecified');
                                setError(undefined);
                                setRevoking(c);
                              }}
                            >
                              {tr('吊销')}
                            </Button>
                          )}
                        </td>
                      )}
                    </tr>
                  );
                })}
                {list.matched.length === 0 && (
                  <tr>
                    <td colSpan={ca.manage ? 7 : 6} className={layout.muted}>
                      {tr('没有匹配的证书')}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <ListPager page={list.current} pages={list.pages} onPage={list.setPage} />
          {more && (
            <p className={styles.caption}>
              {tr('共 {issuedTotal} 张，显示最近 {count} 张', {
                issuedTotal: ca.issued_total,
                count: ca.issued.length,
              })}
            </p>
          )}
        </>
      )}
      {ca.manage && (
        <ConfirmDialog
          open={revoking !== null}
          onOpenChange={(o) => {
            if (!o) {
              setError(undefined);
              setRevoking(null);
            }
          }}
          title={tr('吊销证书 {commonName}？', { commonName: revoking?.common_name ?? '' })}
          description={tr('吊销后不能撤销，{name} 的吊销列表立即列出这张证书。', { name: ca.name })}
          confirmLabel={tr('吊销')}
          danger
          pending={revoke.isPending}
          error={error}
          onConfirm={() => void confirm()}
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
      )}
      {dialog}
    </Section>
  );
}
