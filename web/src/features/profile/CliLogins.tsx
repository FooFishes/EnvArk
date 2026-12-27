import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type ReactNode, useId, useState } from 'react';
import {
  listCliLoginsOptions,
  listCliLoginsQueryKey,
  revokeCliLoginMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { CliDevice } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTime, EMPTY, relativeTime } from '@/lib/format';
import { Button, ConfirmDialog, layout, useToast } from '@/ui';
import styles from './Profile.module.css';

/** 命令行登录: the devices logged in with `envark login`, each revocable. */
export function CliLogins() {
  const headingId = useId();
  const qc = useQueryClient();
  const toast = useToast();
  const { data, isPending, error } = useQuery(listCliLoginsOptions());
  const [revoking, setRevoking] = useState<CliDevice | null>(null);

  const revoke = useMutation({
    ...revokeCliLoginMutation(),
    onSuccess: () => {
      setRevoking(null);
      void qc.invalidateQueries({ queryKey: listCliLoginsQueryKey() });
      toast(tr('已吊销命令行登录'));
    },
  });

  const logins = data?.logins ?? [];
  let placeholder: ReactNode = null;
  if (error) {
    placeholder = <span className={layout.errorText}>{errorMessage(error)}</span>;
  } else if (!isPending && logins.length === 0) {
    placeholder = EMPTY;
  }

  return (
    <section className={styles.devices} aria-labelledby={headingId}>
      <div className={styles.sectionHead}>
        <h2 id={headingId} className={styles.sectionTitle}>
          {tr('命令行登录')}
        </h2>
        <p className={styles.sectionHint}>{tr('通过 envark login 登录的设备')}</p>
      </div>
      <div className={layout.scroll}>
        <table className={layout.table}>
          <thead>
            <tr>
              <th scope="col" className={styles.colDevice}>
                {tr('设备')}
              </th>
              <th scope="col" className={styles.colTime}>
                {tr('登录时间')}
              </th>
              <th scope="col" className={styles.colTime}>
                {tr('最近使用')}
              </th>
              <th scope="col" className={styles.colAction}>
                <span className="sr-only">{tr('操作')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {logins.map((d) => (
              <tr key={d.id}>
                <th scope="row" className={`${styles.method} ${layout.mono}`} title={d.name}>
                  {d.name}
                </th>
                <td>{dateTime(d.created_at)}</td>
                <td>
                  <time dateTime={d.last_used_at} title={dateTime(d.last_used_at)}>
                    {relativeTime(d.last_used_at)}
                  </time>
                </td>
                <td className={styles.actionCell}>
                  <Button size="sm" variant="dangerText" onClick={() => setRevoking(d)}>
                    {tr('吊销')}
                  </Button>
                </td>
              </tr>
            ))}
            {placeholder && (
              <tr>
                <td colSpan={4} className={layout.muted}>
                  {placeholder}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <ConfirmDialog
        open={revoking !== null}
        onOpenChange={(o) => {
          if (!o) {
            setRevoking(null);
            revoke.reset();
          }
        }}
        title={tr('吊销 {name} 的命令行登录？', { name: revoking?.name ?? '' })}
        description={tr('吊销后该设备上的 envark 立即无法读取密钥，需重新执行 envark login')}
        confirmLabel={tr('吊销')}
        danger
        pending={revoke.isPending}
        error={revoke.error ? errorMessage(revoke.error) : undefined}
        onConfirm={() => revoking && revoke.mutate({ path: { id: revoking.id } })}
      />
    </section>
  );
}
