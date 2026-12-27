import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { Download } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import {
  deleteKmsKeyMutation,
  getKmsKeyOptions,
  getKmsKeyQueryKey,
  listKmsKeysQueryKey,
  listProjectsQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTime, EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, CopyButton, copyText, layout, Tag, useToast } from '@/ui';
import styles from './Kms.module.css';
import { algorithmLabel, operationLabels, purposeLabels, shortDigest } from './labels';

/** A KMS key: what it is, its public key and its recent uses. */
export function KeyDetail({ org, project, name }: { org: string; project: string; name: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const { data: k } = useSuspenseQuery(getKmsKeyOptions({ path: { org, project, key: name } }));
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string>();
  const { guard, dialog } = useReauth();
  const remove = useMutation(deleteKmsKeyMutation());

  const copy = async () => {
    const ok = await copyText(k.public_key ?? '');
    if (!ok) toast(tr('复制失败，浏览器没有授予剪贴板权限'));
    return ok;
  };
  const download = () => {
    const url = URL.createObjectURL(new Blob([k.public_key ?? ''], { type: 'application/x-pem-file' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = `${k.name}.pub.pem`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const confirmDelete = async () => {
    setError(undefined);
    try {
      const done = await guard(tr('删除 KMS 密钥 {name}', { name: k.name }), async () => {
        await remove.mutateAsync({ path: { org, project, key: name } });
        qc.removeQueries({ queryKey: getKmsKeyQueryKey({ path: { org, project, key: name } }) });
        void qc.invalidateQueries({ queryKey: listKmsKeysQueryKey({ path: { org } }).slice(0, 1) });
        void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
        toast(tr('已删除 KMS 密钥 {name}', { name: k.name }));
        void navigate({ to: '/o/$org/kms', params: { org } });
      });
      if (!done) setDeleting(false);
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  // Only the rights the key's purpose puts to use.
  const can = [
    k.purpose === 'sign' && k.can.sign && tr('签名'),
    k.purpose === 'encrypt' && k.can.crypt && tr('加解密'),
    k.can.manage && tr('管理密钥'),
  ].filter(Boolean);

  return (
    <div className={styles.page}>
      <section className={clsx(layout.island, styles.main)} aria-label={k.name} data-surface>
        <div className={styles.head}>
          <h1 className={styles.title}>{k.name}</h1>
          <Tag variant="outline">{purposeLabels[k.purpose]}</Tag>
          {k.protected && <Tag variant="ink">{tr('受保护')}</Tag>}
          <span className={layout.spacer} />
          {k.can.manage && (
            <Button variant="dangerText" onClick={() => setDeleting(true)}>
              {tr('删除')}
            </Button>
          )}
        </div>
        {k.public_key && (
          <Section
            title={tr('公钥')}
            actions={
              <>
                <CopyButton size="sm" onCopy={copy} />
                <Button size="sm" icon={<Download size={14} strokeWidth={2.2} />} onClick={download}>
                  {tr('下载')}
                </Button>
              </>
            }
          >
            <pre className={styles.pem}>{k.public_key}</pre>
          </Section>
        )}
        <Section title={tr('最近的使用记录')}>
          {k.usage.length === 0 ? (
            <span className={styles.none}>{EMPTY}</span>
          ) : (
            <div className={styles.scroll}>
              <table className={clsx(layout.table, layout.dense)}>
                <thead>
                  <tr>
                    <th scope="col">{tr('操作')}</th>
                    <th scope="col">{tr('制品摘要')}</th>
                    <th scope="col">{tr('调用方')}</th>
                    <th scope="col">IP</th>
                    <th scope="col">{tr('时间')}</th>
                  </tr>
                </thead>
                <tbody>
                  {k.usage.map((u, i) => (
                    // biome-ignore lint/suspicious/noArrayIndexKey: uses have no id and never reorder within a page
                    <tr key={i}>
                      <th scope="row">{operationLabels[u.operation]}</th>
                      <td className={clsx(styles.value, !u.digest && styles.none)} title={u.digest}>
                        {u.digest ? shortDigest(u.digest) : EMPTY}
                      </td>
                      <td>
                        <span className={styles.actor}>
                          {u.actor}
                          {u.actor_type === 'machine' && <Tag variant="quiet">{tr('机器身份||one')}</Tag>}
                        </span>
                      </td>
                      <td className={clsx(styles.value, !u.ip && styles.none)}>{u.ip || EMPTY}</td>
                      <td>{dateTime(u.at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Section>
      </section>
      <aside className={clsx(layout.island, styles.aside)} aria-label={tr('密钥概况')}>
        <dl className={styles.dl}>
          <dt>{tr('项目')}</dt>
          <dd className={styles.mono}>{k.project}</dd>
          <dt>{tr('算法')}</dt>
          <dd>{algorithmLabel(k.algorithm)}</dd>
          <dt>{tr('私钥')}</dt>
          <dd>{tr('不可导出')}</dd>
          <dt>{tr('说明')}</dt>
          <dd className={k.description ? undefined : styles.none}>{k.description || EMPTY}</dd>
          <dt>{tr('创建')}</dt>
          <dd>
            {dateTime(k.created_at)}
            <span className={styles.caption}>{k.created_by}</span>
          </dd>
          <dt>{tr('最近使用')}</dt>
          <dd className={k.last_used_at ? undefined : styles.none}>
            {k.last_used_at ? dateTime(k.last_used_at) : EMPTY}
          </dd>
          <dt>{tr('我的权限')}</dt>
          <dd className={can.length ? undefined : styles.none}>{can.length ? can.join(tr('、')) : EMPTY}</dd>
        </dl>
      </aside>
      <ConfirmDialog
        open={deleting}
        onOpenChange={(o) => {
          if (!o) setError(undefined);
          setDeleting(o);
        }}
        title={tr('删除 KMS 密钥 {name}？', { name: k.name })}
        description={tr('私钥随之销毁，已签名的制品仍可用公钥验签，已加密的数据无法再解密。')}
        confirmLabel={tr('删除')}
        danger
        confirmName={k.name}
        pending={remove.isPending}
        error={error}
        onConfirm={() => void confirmDelete()}
      />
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
