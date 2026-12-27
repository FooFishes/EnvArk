import { type QueryClient, useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { type ReactNode, useState } from 'react';
import {
  deleteAppRoleMutation,
  deleteTrustRuleMutation,
  getAppRoleOptions,
  getAppRoleQueryKey,
  getTrustRuleOptions,
  getTrustRuleQueryKey,
  listMachineIdentitiesQueryKey,
  regenerateAppRoleSecretMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { AppRoleSecretOutputBody, MachinePolicy, MachinesOutputBody } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { EMPTY, relativeTime } from '@/lib/format';
import { Button, buttonClass, ConfirmDialog, layout, Tag, useToast } from '@/ui';
import { invalidateMembers, useMembersAccess } from '../access';
import styles from '../Members.module.css';
import { ActionTags, longDate, ScopeView, SectionHead, useEnvColors } from '../ui';
import { AppRoleDialog } from './AppRoleDialog';
import { machineError } from './errors';
import { IssuerName } from './IssuerName';
import { branchesText, machineKindLabels } from './labels';
import { AppRoleStatusTag } from './MachineList';
import m from './Machines.module.css';
import { SecretDialog } from './SecretDialog';
import { TrustRuleDialog } from './TrustRuleDialog';

/** The page of one AppRole: its settings, its path policies, and what an administrator can do with it. */
export function AppRoleDetail({ org, id }: { org: string; id: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const access = useMembersAccess(org);
  const key = getAppRoleQueryKey({ path: { org, approle: id } });
  const { data } = useSuspenseQuery(getAppRoleOptions({ path: { org, approle: id } }));
  const [editing, setEditing] = useState(false);
  const [regenerating, setRegenerating] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [secret, setSecret] = useState<AppRoleSecretOutputBody | null>(null);
  const r = data.approle;
  const edit = access.machines === 'edit';

  const regenerate = useMutation({
    ...regenerateAppRoleSecretMutation(),
    onSuccess: (out) => {
      void invalidateMembers(qc);
      setRegenerating(false);
      setSecret(out);
    },
  });
  const remove = useMutation({
    ...deleteAppRoleMutation(),
    onSuccess: async () => {
      toast(tr('已删除 AppRole {name}', { name: r.name }));
      forget(qc, org, r.id);
      void invalidateMembers(qc, key);
      // Leave the page before dropping its data, so nothing asks for what is gone.
      await navigate({ to: '/o/$org/members/machines', params: { org } });
      qc.removeQueries({ queryKey: key });
    },
  });

  return (
    <section className={clsx(layout.island, m.page)} aria-label="AppRole" data-surface>
      <Head
        name={r.name}
        kind="approle"
        status={<AppRoleStatusTag approle={r} />}
        readOnly={!edit}
        actions={
          <>
            <Button onClick={() => setEditing(true)}>{tr('编辑')}</Button>
            <Button onClick={() => setRegenerating(true)}>{tr('重新生成 Secret')}</Button>
            <Button variant="dangerText" onClick={() => setDeleting(true)}>
              {tr('删除 AppRole')}
            </Button>
          </>
        }
      />
      <dl className={m.attrs}>
        <dt>Client ID</dt>
        <dd className={m.mono}>{r.client_id}</dd>
        <dt>{tr('IP 白名单')}</dt>
        <dd className={m.mono}>{r.ip_allowlist.join(tr('、'))}</dd>
        <dt>{tr('有效期至')}</dt>
        <dd>{longDate(r.expires_at)}</dd>
        <dt>{tr('续期次数')}</dt>
        <dd>
          {tr('已用 {renewals} 次，最多 {maxRenewals} 次', {
            renewals: r.renewals,
            maxRenewals: r.max_renewals,
          })}
        </dd>
        <dt>{tr('Secret 生成于')}</dt>
        <dd>{longDate(r.secret_created_at)}</dd>
        <dt>{tr('最近认证')}</dt>
        <dd className={r.last_auth_at ? undefined : styles.none}>{relativeTime(r.last_auth_at)}</dd>
        <dt>{tr('创建时间')}</dt>
        <dd>{longDate(r.created_at)}</dd>
      </dl>
      <Policies org={org} id={r.id} policies={data.policies} />
      {editing && <AppRoleDialog org={org} approle={r} open onOpenChange={setEditing} />}
      {secret && (
        <SecretDialog
          org={org}
          title={tr('Secret 已重新生成')}
          approle={secret.approle}
          secret={secret.secret}
          onClose={() => setSecret(null)}
        />
      )}
      <ConfirmDialog
        open={regenerating}
        onOpenChange={(o) => {
          setRegenerating(o);
          if (!o) regenerate.reset();
        }}
        title={tr('重新生成 {name} 的 Secret？', { name: r.name })}
        description={tr('旧的 Secret 与用它换取的访问令牌立即失效，续期次数从 0 开始计算。')}
        confirmLabel={tr('重新生成')}
        pending={regenerate.isPending}
        error={machineError(regenerate.error)}
        onConfirm={() => regenerate.mutate({ path: { org, approle: r.id } })}
      />
      <ConfirmDialog
        open={deleting}
        onOpenChange={(o) => {
          setDeleting(o);
          if (!o) remove.reset();
        }}
        title={tr('删除 AppRole {name}？', { name: r.name })}
        description={deleteDescription(tr('使用它的调用方无法再认证'), data.policies.length)}
        confirmLabel={tr('删除')}
        danger
        pending={remove.isPending}
        error={machineError(remove.error)}
        onConfirm={() => remove.mutate({ path: { org, approle: r.id } })}
      />
    </section>
  );
}

/** The page of one OIDC trust rule. */
export function TrustRuleDetail({ org, id }: { org: string; id: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const access = useMembersAccess(org);
  const key = getTrustRuleQueryKey({ path: { org, rule: id } });
  const { data } = useSuspenseQuery(getTrustRuleOptions({ path: { org, rule: id } }));
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const r = data.trust_rule;
  const edit = access.machines === 'edit';

  const remove = useMutation({
    ...deleteTrustRuleMutation(),
    onSuccess: async () => {
      toast(tr('已删除信任规则 {name}', { name: r.name }));
      forget(qc, org, r.id);
      void invalidateMembers(qc, key);
      // Leave the page before dropping its data, so nothing asks for what is gone.
      await navigate({ to: '/o/$org/members/machines', params: { org } });
      qc.removeQueries({ queryKey: key });
    },
  });

  return (
    <section className={clsx(layout.island, m.page)} aria-label={tr('信任规则')} data-surface>
      <Head
        name={r.name}
        kind="oidc"
        readOnly={!edit}
        actions={
          <>
            <Button onClick={() => setEditing(true)}>{tr('编辑')}</Button>
            <Button variant="dangerText" onClick={() => setDeleting(true)}>
              {tr('删除信任规则')}
            </Button>
          </>
        }
      />
      <dl className={m.attrs}>
        <dt>{tr('签发方')}</dt>
        <dd>
          <IssuerName provider={r.provider} />
        </dd>
        <dt>Issuer</dt>
        <dd className={m.mono}>{r.issuer}</dd>
        <dt>{tr('受众')}</dt>
        <dd className={m.mono}>{r.audience}</dd>
        <dt>{tr('仓库')}</dt>
        <dd className={m.mono}>{r.repository}</dd>
        <dt>{tr('分支')}</dt>
        <dd className={m.mono}>{branchesText(r.branches)}</dd>
        <dt>{tr('环境')}</dt>
        <dd className={r.environment ? m.mono : styles.none}>{r.environment || EMPTY}</dd>
        <dt>{tr('最近认证')}</dt>
        <dd className={r.last_auth_at ? undefined : styles.none}>{relativeTime(r.last_auth_at)}</dd>
        <dt>{tr('创建时间')}</dt>
        <dd>{longDate(r.created_at)}</dd>
      </dl>
      <Policies org={org} id={r.id} policies={data.policies} />
      {editing && <TrustRuleDialog org={org} rule={r} open onOpenChange={setEditing} />}
      <ConfirmDialog
        open={deleting}
        onOpenChange={(o) => {
          setDeleting(o);
          if (!o) remove.reset();
        }}
        title={tr('删除信任规则 {name}？', { name: r.name })}
        description={deleteDescription(tr('匹配它的流水线无法再换取访问令牌'), data.policies.length)}
        confirmLabel={tr('删除')}
        danger
        pending={remove.isPending}
        error={machineError(remove.error)}
        onConfirm={() => remove.mutate({ path: { org, rule: r.id } })}
      />
    </section>
  );
}

/** Takes a deleted identity out of the cached list, so the list never shows it again. */
function forget(qc: QueryClient, org: string, id: string) {
  qc.setQueryData<MachinesOutputBody>(listMachineIdentitiesQueryKey({ path: { org } }), (d) =>
    d
      ? {
          approles: d.approles.filter((x) => x.id !== id),
          trust_rules: d.trust_rules.filter((x) => x.id !== id),
        }
      : d,
  );
}

function deleteDescription(effect: string, policies: number): string {
  return policies > 0
    ? tr('{effect}，它的 {policies} 条路径策略一并删除。', { effect, policies })
    : tr('{effect}。', { effect });
}

function Head({
  name,
  kind,
  status,
  readOnly,
  actions,
}: {
  name: string;
  kind: 'approle' | 'oidc';
  status?: ReactNode;
  readOnly: boolean;
  actions: ReactNode;
}) {
  return (
    <div className={m.head}>
      <h2 className={m.title}>{name}</h2>
      <Tag variant="quiet">{machineKindLabels[kind]}</Tag>
      {status}
      {readOnly && <Tag variant="weak">{tr('只读')}</Tag>}
      <span className={layout.spacer} />
      {!readOnly && actions}
    </div>
  );
}

/** The path policies granted to a machine identity. */
function Policies({ org, id, policies }: { org: string; id: string; policies: MachinePolicy[] }) {
  const access = useMembersAccess(org);
  const color = useEnvColors(org);
  return (
    <div className={m.block}>
      <SectionHead
        label={tr('路径策略')}
        action={
          access.policies === 'edit' && (
            <Link
              to="/o/$org/members/policies/new"
              params={{ org }}
              search={{ subject_type: 'machine', subject: id }}
              className={buttonClass({ size: 'sm', variant: 'secondary' })}
            >
              {tr('新建路径策略')}
            </Link>
          )
        }
      />
      {policies.length === 0 ? (
        <span className={styles.none}>{EMPTY}</span>
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                <th scope="col" className={styles.w20}>
                  {tr('项目')}
                </th>
                <th scope="col" className={styles.w30}>
                  {tr('授权范围')}
                </th>
                <th scope="col" className={styles.w50}>
                  {tr('动作权限')}
                </th>
              </tr>
            </thead>
            <tbody>
              {policies.map((p) => (
                <tr key={p.id}>
                  <th scope="row" className={styles.project}>
                    {p.project.name}
                  </th>
                  <td>
                    <ScopeView scope={p.scope} color={(env) => color(p.project.name, env)} />
                  </td>
                  <td>
                    <ActionTags scope={p.scope} actions={p.actions} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
