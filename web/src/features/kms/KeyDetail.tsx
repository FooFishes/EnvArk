import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { Copy, Download } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import {
  deleteKmsKeyMutation,
  getKmsKeyOptions,
  getKmsKeyQueryKey,
  listKmsKeysQueryKey,
  listProjectsQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import { useReauth } from '@/features/project/Reauth';
import { errorMessage } from '@/lib/errors';
import { dateTime, EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, layout, Tag, useToast } from '@/ui';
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

  const copy = () =>
    void navigator.clipboard?.writeText(k.public_key ?? '').then(
      () => toast('已复制公钥'),
      () => toast('复制失败，浏览器没有授予剪贴板权限'),
    );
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
      const done = await guard(`删除 KMS 密钥 ${k.name}`, async () => {
        await remove.mutateAsync({ path: { org, project, key: name } });
        qc.removeQueries({ queryKey: getKmsKeyQueryKey({ path: { org, project, key: name } }) });
        void qc.invalidateQueries({ queryKey: listKmsKeysQueryKey({ path: { org } }).slice(0, 1) });
        void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
        toast(`已删除 KMS 密钥 ${k.name}`);
        void navigate({ to: '/o/$org/kms', params: { org } });
      });
      if (!done) setDeleting(false);
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  // Only the rights the key's purpose puts to use.
  const can = [
    k.purpose === 'sign' && k.can.sign && '签名',
    k.purpose === 'encrypt' && k.can.crypt && '加解密',
    k.can.manage && '管理密钥',
  ].filter(Boolean);

  return (
    <div className={styles.page}>
      <section className={clsx(layout.island, styles.main)} aria-label={k.name} data-surface>
        <div className={styles.head}>
          <h1 className={styles.title}>{k.name}</h1>
          <Tag variant="outline">{purposeLabels[k.purpose]}</Tag>
          {k.protected && <Tag variant="ink">受保护</Tag>}
          <span className={layout.spacer} />
          {k.can.manage && (
            <Button variant="dangerText" onClick={() => setDeleting(true)}>
              删除
            </Button>
          )}
        </div>

        {k.public_key && (
          <Section
            title="公钥"
            actions={
              <>
                <Button size="sm" icon={<Copy size={14} strokeWidth={2.2} />} onClick={copy}>
                  复制
                </Button>
                <Button size="sm" icon={<Download size={14} strokeWidth={2.2} />} onClick={download}>
                  下载
                </Button>
              </>
            }
          >
            <pre className={styles.pem}>{k.public_key}</pre>
          </Section>
        )}

        <Section title="最近的使用记录">
          {k.usage.length === 0 ? (
            <span className={styles.none}>{EMPTY}</span>
          ) : (
            <div className={styles.scroll}>
              <table className={clsx(layout.table, layout.dense)}>
                <thead>
                  <tr>
                    <th scope="col">操作</th>
                    <th scope="col">制品摘要</th>
                    <th scope="col">调用方</th>
                    <th scope="col">IP</th>
                    <th scope="col">时间</th>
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
                          {u.actor_type === 'machine' && <Tag variant="quiet">机器身份</Tag>}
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

      <aside className={clsx(layout.island, styles.aside)} aria-label="密钥概况">
        <dl className={styles.dl}>
          <dt>项目</dt>
          <dd className={styles.mono}>{k.project}</dd>
          <dt>算法</dt>
          <dd>{algorithmLabel(k.algorithm)}</dd>
          <dt>私钥</dt>
          <dd>不可导出</dd>
          <dt>说明</dt>
          <dd className={k.description ? undefined : styles.none}>{k.description || EMPTY}</dd>
          <dt>创建</dt>
          <dd>
            {dateTime(k.created_at)}
            <span className={styles.caption}>{k.created_by}</span>
          </dd>
          <dt>最近使用</dt>
          <dd className={k.last_used_at ? undefined : styles.none}>
            {k.last_used_at ? dateTime(k.last_used_at) : EMPTY}
          </dd>
          <dt>我的权限</dt>
          <dd className={can.length ? undefined : styles.none}>{can.length ? can.join('、') : EMPTY}</dd>
        </dl>
      </aside>

      <ConfirmDialog
        open={deleting}
        onOpenChange={(o) => {
          if (!o) setError(undefined);
          setDeleting(o);
        }}
        title={`删除 KMS 密钥 ${k.name}？`}
        description="私钥随之销毁，已签名的制品仍可用公钥验签，已加密的数据无法再解密。"
        confirmLabel="删除"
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
