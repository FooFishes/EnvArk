import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { type ReactNode, useId, useState } from 'react';
import {
  getApprovalProtectionOptions,
  setEnvironmentProtectionMutation,
  setKmsKeyProtectionMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { ListPager, ListSearch, matchesFilter, useListState } from '@/features/lists/list';
import { paginate } from '@/features/members/ui';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { EMPTY } from '@/lib/format';
import { ConfirmDialog, EnvChip, layout, Switch, Tag, useToast } from '@/ui';
import styles from './Approvals.module.css';
import { invalidateProtection } from './access';

function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section className={styles.section} aria-labelledby={id}>
      <h2 id={id} className={layout.sectionLabel}>
        {title}
      </h2>
      {children}
    </section>
  );
}

/** 审批 › 审批保护: a switch for every environment and every KMS signing key. */
export function Protection({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { data } = useSuspenseQuery(getApprovalProtectionOptions({ path: { org } }));
  const settle = (what: string, on: boolean) => ({
    onSuccess: () => {
      toast(on ? tr('已开启 {what} 的审批保护', { what }) : tr('已关闭 {what} 的审批保护', { what }));
      void invalidateProtection(qc, org);
      // Environment pages show the 受保护 mark.
      void qc.invalidateQueries();
    },
    onError: (err: unknown) => toast(errorMessage(err)),
  });
  const env = useMutation(setEnvironmentProtectionMutation());
  const key = useMutation(setKmsKeyProtectionMutation());
  const search = useListState();
  const envPage = useListState('env');
  const keyPage = useListState('kms');
  const envs = paginate(
    data.environments.filter((e) => matchesFilter(search.q, e.project, e.environment)),
    envPage.page,
  );
  const signing = paginate(
    data.kms_keys.filter((k) => matchesFilter(search.q, k.project, k.key)),
    keyPage.page,
  );
  // Turning protection off waits for a confirmation.
  const [off, setOff] = useState<{ name: string; kind: 'env' | 'key'; run: () => void }>();

  return (
    <>
      <ConfirmDialog
        open={off !== undefined}
        onOpenChange={(o) => !o && setOff(undefined)}
        title={tr('关闭 {name} 的审批保护？', { name: off?.name ?? '' })}
        description={
          off?.kind === 'key'
            ? tr('关闭后，使用这个密钥签名不再需要审批。')
            : tr('关闭后，这个环境的改动不再需要审批，保存即生效。')
        }
        confirmLabel={tr('关闭||off')}
        danger
        onConfirm={() => {
          off?.run();
          setOff(undefined);
        }}
      />
      {!data.edit && (
        <div>
          <Tag variant="weak">{tr('只读')}</Tag>
        </div>
      )}
      <ListSearch label={tr('搜索项目、环境或密钥')} value={search.q} onChange={search.setQuery} />
      <Section title={tr('环境||many')}>
        <div className={styles.scroll}>
          <table className={clsx(layout.table, layout.dense, styles.items)}>
            <thead>
              <tr>
                <th scope="col">{tr('项目')}</th>
                <th scope="col">{tr('环境')}</th>
                <th scope="col" className={styles.colStatus}>
                  {tr('审批保护')}
                </th>
              </tr>
            </thead>
            <tbody>
              {envs.rows.map((e) => {
                const name = `${e.project}/${e.environment}`;
                return (
                  <tr key={name}>
                    <td className={styles.mono}>{e.project}</td>
                    <td>
                      <EnvChip name={e.environment} color={e.color} protectedEnv={e.protected} pill />
                    </td>
                    <td>
                      <Switch
                        checked={e.protected}
                        disabled={!data.edit || env.isPending}
                        label={<span className="sr-only">{tr('{name} 的审批保护', { name })}</span>}
                        onCheckedChange={(on) => {
                          const run = () =>
                            env.mutate(
                              {
                                path: { org, project: e.project, environment: e.environment },
                                body: { protected: on },
                              },
                              settle(name, on),
                            );
                          if (on) run();
                          else setOff({ name, kind: 'env', run });
                        }}
                      />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          <ListPager page={envs.current} pages={envs.pages} onPage={envPage.setPage} />
        </div>
      </Section>
      <Section title={tr('KMS 签名密钥')}>
        {data.kms_keys.length === 0 ? (
          <span className={styles.muted}>{EMPTY}</span>
        ) : (
          <div className={styles.scroll}>
            <table className={clsx(layout.table, layout.dense, styles.items)}>
              <thead>
                <tr>
                  <th scope="col">{tr('项目')}</th>
                  <th scope="col">{tr('密钥||kms')}</th>
                  <th scope="col">{tr('算法')}</th>
                  <th scope="col" className={styles.colStatus}>
                    {tr('审批保护')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {signing.rows.map((k) => {
                  const name = `${k.project}/${k.key}`;
                  return (
                    <tr key={name}>
                      <td className={styles.mono}>{k.project}</td>
                      <td className={styles.mono}>{k.key}</td>
                      <td className={styles.mono}>{k.algorithm}</td>
                      <td>
                        <Switch
                          checked={k.protected}
                          disabled={!data.edit || key.isPending}
                          label={<span className="sr-only">{tr('{name} 的审批保护', { name })}</span>}
                          onCheckedChange={(on) => {
                            const run = () =>
                              key.mutate(
                                { path: { org, project: k.project, key: k.key }, body: { protected: on } },
                                settle(name, on),
                              );
                            if (on) run();
                            else setOff({ name, kind: 'key', run });
                          }}
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            <ListPager page={signing.current} pages={signing.pages} onPage={keyPage.setPage} />
          </div>
        )}
      </Section>
    </>
  );
}
