import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { useId, useState } from 'react';
import {
  addGroupMemberMutation,
  disableMemberMutation,
  enableMemberMutation,
  getMemberOptions,
  getMeOptions,
  grantRoleMutation,
  listGroupsOptions,
  listRolesOptions,
  removeGroupMemberMutation,
  revokeRoleMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Grant, MemberSummary, PolicyGrant, RolesOutputBody } from '@/api/gen/types.gen';
import { EMPTY, relativeTime } from '@/lib/format';
import { Button, buttonClass, ConfirmDialog, FilterChip, layout, Menu, MenuItem, Tag, useToast } from '@/ui';
import { invalidateMembers, useMembersAccess, useMeta } from './access';
import { EmailRow } from './EmailDialog';
import { memberError } from './errors';
import { hasOtherLogin, LoginMethodDialog, useLoginOptions, useMayChangeLogin } from './LoginMethodDialog';
import { builtinRoleNames, builtinRoleScope, grantableBuiltins, mfaText, roleName, sentence } from './labels';
import styles from './Members.module.css';
import { visibleMenus } from './menus';
import { permissionSummary } from './permissions';
import d from './UserDetail.module.css';
import { ActionTags, Avatar, longDate, ScopeView, SectionHead, useEnvColors } from './ui';

type Source = 'all' | 'self' | 'group';

/** A user's page: account facts, roles, groups, and every permission they end up with. */
export function UserDetail({ org, username }: { org: string; username: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const meta = useMeta();
  const access = useMembersAccess(org);
  const { data: me } = useQuery(getMeOptions());
  const { data } = useSuspenseQuery(getMemberOptions({ path: { org, user: username } }));
  const { data: roles } = useQuery({
    ...listRolesOptions({ path: { org } }),
    enabled: access.roles !== 'none',
  });
  const { data: groups } = useQuery({
    ...listGroupsOptions({ path: { org } }),
    enabled: access.groups === 'edit',
  });
  const color = useEnvColors(org);
  const effectiveId = useId();
  const [source, setSource] = useState<Source>('all');
  const [revoking, setRevoking] = useState<Grant | null>(null);
  const [disabling, setDisabling] = useState(false);
  const [changingLogin, setChangingLogin] = useState(false);

  const m = data.member;
  const refresh = () => invalidateMembers(qc);

  const grant = useMutation({ ...grantRoleMutation(), onSuccess: () => void refresh() });
  const revoke = useMutation({ ...revokeRoleMutation(), onSuccess: () => void refresh() });
  const join = useMutation({ ...addGroupMemberMutation(), onSuccess: () => void refresh() });
  const leave = useMutation({ ...removeGroupMemberMutation(), onSuccess: () => void refresh() });
  const disable = useMutation({ ...disableMemberMutation(), onSuccess: () => void refresh() });
  const enable = useMutation({ ...enableMemberMutation(), onSuccess: () => void refresh() });

  const resetActions = () => {
    grant.reset();
    join.reset();
    leave.reset();
    enable.reset();
  };

  const direct = new Set(m.roles.filter((g) => g.binding_id && !g.via).map((g) => g.role.id));
  const roleChoices = [
    ...grantableBuiltins.map((id) => ({ id, name: builtinRoleNames[id] ?? id })),
    ...(roles?.custom ?? []).map((r) => ({ id: r.id, name: r.name })),
  ].filter((r) => !direct.has(r.id));
  const groupChoices = (groups?.groups ?? []).filter((g) => !m.groups.some((x) => x.id === g.id));

  // Instance administrators answer to the instance; only another instance administrator can
  // disable one or change their login method.
  const instanceAdmin = m.roles.some((g) => g.role.id === 'instance_admin');
  const canManage =
    access.users === 'edit' && !data.is_self && (!instanceAdmin || Boolean(me?.user.is_instance_admin));
  const loginOptions = useLoginOptions(canManage);
  // An organization administrator's login method is changed only by another one.
  const mayChangeLogin = useMayChangeLogin(org, m, canManage);
  const canChangeLogin = canManage && mayChangeLogin && hasOtherLogin(m, loginOptions);

  const roleRows = m.roles.filter((g) => source === 'all' || (source === 'self' ? !g.via : Boolean(g.via)));
  const policyRows = data.policies.filter(
    (p) => source === 'all' || (source === 'self' ? !p.via : Boolean(p.via)),
  );
  const selfCount = m.roles.filter((g) => !g.via).length + data.policies.filter((p) => !p.via).length;
  const groupCount = m.roles.filter((g) => g.via).length + data.policies.filter((p) => p.via).length;
  const menus = visibleMenus(data.permissions, data.policies, meta);
  const sectionError = memberError(grant.error ?? join.error ?? leave.error ?? enable.error);

  return (
    <div className={d.layout}>
      <section className={clsx(layout.island, d.info)} aria-label="用户信息" data-surface>
        <div className={d.head}>
          <Avatar name={m.username} large muted={m.disabled} />
          <div className={d.headText}>
            <h2 className={d.title}>{m.username}</h2>
            {(m.email || m.display_name) && <span className={styles.meta}>{m.email || m.display_name}</span>}
          </div>
          {m.disabled ? <Tag variant="weak">已停用</Tag> : <Tag>正常</Tag>}
        </div>

        <dl className={d.attrs}>
          <EmailRow org={org} member={m} canEdit={canManage} />
          <dt>登录方式</dt>
          <dd className={d.withAction}>
            <span className={m.login_method === 'none' ? styles.none : undefined}>{loginMethodText(m)}</span>
            {canChangeLogin && (
              <Button
                size="sm"
                variant="link"
                aria-label="更换登录方式"
                onClick={() => setChangingLogin(true)}
              >
                更换
              </Button>
            )}
          </dd>
          <dt>两步验证</dt>
          <dd className={m.mfa.length ? undefined : styles.none}>{mfaText(m.mfa) ?? '未绑定'}</dd>
          <dt>加入时间</dt>
          <dd>{longDate(m.joined_at)}</dd>
          <dt>最近登录</dt>
          <dd className={m.last_login_at ? undefined : styles.none}>{relativeTime(m.last_login_at)}</dd>
        </dl>

        {sectionError && (
          <p role="alert" className={styles.error}>
            {sectionError}
          </p>
        )}

        <div className={d.section}>
          <SectionHead
            label="身份"
            action={
              access.roles === 'edit' &&
              roleChoices.length > 0 && (
                <Menu align="end" trigger={<Button size="sm">授予身份</Button>}>
                  {roleChoices.map((r) => (
                    <MenuItem
                      key={r.id}
                      onClick={() => {
                        resetActions();
                        grant.mutate(
                          { path: { org }, body: { role: r.id, subject_type: 'user', subject_id: m.id } },
                          { onSuccess: () => toast(`已授予身份 ${r.name}`) },
                        );
                      }}
                    >
                      {r.name}
                    </MenuItem>
                  ))}
                </Menu>
              )
            }
          />
          {m.roles.map((g) => (
            <div key={`${g.role.id}-${g.binding_id ?? 'account'}`} className={d.row}>
              <RoleLink org={org} grant={g} canOpen={access.roles !== 'none'} />
              <span className={styles.meta}>
                {g.via ? (
                  <>
                    来自{' '}
                    <GroupLink org={org} id={g.via.id} name={g.via.name} canOpen={access.groups !== 'none'} />
                  </>
                ) : (
                  '用户自身'
                )}
              </span>
              <span className={d.rowAction}>
                {access.roles === 'edit' && g.binding_id && !g.via && (
                  <Button size="sm" variant="dangerText" onClick={() => setRevoking(g)}>
                    收回
                  </Button>
                )}
              </span>
            </div>
          ))}
        </div>

        <div className={d.section}>
          <SectionHead
            label="所属用户组"
            action={
              access.groups === 'edit' &&
              groupChoices.length > 0 && (
                <Menu align="end" trigger={<Button size="sm">加入用户组</Button>}>
                  {groupChoices.map((g) => (
                    <MenuItem
                      key={g.id}
                      onClick={() => {
                        resetActions();
                        join.mutate(
                          { path: { org, group: g.id }, body: { user: m.username } },
                          { onSuccess: () => toast(`已加入用户组 ${g.name}`) },
                        );
                      }}
                    >
                      {g.name}
                    </MenuItem>
                  ))}
                </Menu>
              )
            }
          />
          {data.groups.length === 0 && <span className={styles.none}>{EMPTY}</span>}
          {data.groups.map((g) => (
            <div key={g.id} className={d.row}>
              <GroupLink org={org} id={g.id} name={g.name} canOpen={access.groups !== 'none'} strong />
              <span className={styles.meta}>{g.member_count} 名成员</span>
              <span className={d.rowAction}>
                {access.groups === 'edit' && (
                  <Button
                    size="sm"
                    pending={leave.isPending && leave.variables?.path.group === g.id}
                    onClick={() => {
                      resetActions();
                      leave.mutate(
                        { path: { org, group: g.id, user: m.username } },
                        { onSuccess: () => toast(`已移出用户组 ${g.name}`) },
                      );
                    }}
                  >
                    移出
                  </Button>
                )}
              </span>
            </div>
          ))}
        </div>

        {access.users === 'edit' && !data.is_self && (
          <div className={d.foot}>
            <span className={layout.spacer} />
            {m.disabled ? (
              <Button
                variant="secondary"
                size="lg"
                pending={enable.isPending}
                onClick={() => {
                  resetActions();
                  enable.mutate(
                    { path: { org, user: m.username } },
                    { onSuccess: () => toast(`已启用用户 ${m.username}`) },
                  );
                }}
              >
                启用用户
              </Button>
            ) : (
              canManage && (
                <Button variant="dangerText" size="lg" onClick={() => setDisabling(true)}>
                  停用用户
                </Button>
              )
            )}
          </div>
        )}
      </section>

      <section className={clsx(layout.island, d.effective)} aria-labelledby={effectiveId}>
        <div className={d.effectiveHead}>
          <h2 id={effectiveId} className={d.title}>
            生效权限
          </h2>
          <span className={styles.meta}>
            {m.roles.length} 个身份，{data.policies.length} 条路径策略
          </span>
          <span className={layout.spacer} />
          <FilterChip pressed={source === 'all'} onClick={() => setSource('all')}>
            全部（{m.roles.length + data.policies.length}）
          </FilterChip>
          <FilterChip pressed={source === 'self'} onClick={() => setSource('self')}>
            用户自身（{selfCount}）
          </FilterChip>
          <FilterChip pressed={source === 'group'} onClick={() => setSource('group')}>
            来自用户组（{groupCount}）
          </FilterChip>
        </div>

        <div className={d.block}>
          <h3 className={clsx(layout.sectionLabel, d.blockLabel)}>身份（{roleRows.length}）</h3>
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w36}>
                    名称
                  </th>
                  <th scope="col" className={styles.w40}>
                    可查看与可修改的设置项
                  </th>
                  <th scope="col" className={styles.w24}>
                    来源
                  </th>
                </tr>
              </thead>
              <tbody>
                {roleRows.map((g) => {
                  const scope = roleScope(g, roles, meta);
                  return (
                    <tr key={`${g.role.id}-${g.binding_id ?? 'account'}`}>
                      <th scope="row">
                        <RoleLink org={org} grant={g} canOpen={access.roles !== 'none'} />
                      </th>
                      <td className={scope ? undefined : styles.none} title={scope}>
                        {scope || EMPTY}
                      </td>
                      <td>
                        <SourceCell org={org} via={g.via} canOpen={access.groups !== 'none'} />
                      </td>
                    </tr>
                  );
                })}
                {roleRows.length === 0 && (
                  <tr>
                    <td colSpan={3} className={styles.none}>
                      {EMPTY}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>

        <div className={d.block}>
          <h3 className={clsx(layout.sectionLabel, d.blockLabel)}>路径策略（{policyRows.length}）</h3>
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w16}>
                    项目
                  </th>
                  <th scope="col" className={styles.w20}>
                    授权范围
                  </th>
                  <th scope="col" className={styles.w40}>
                    动作权限
                  </th>
                  <th scope="col" className={styles.w24}>
                    来源
                  </th>
                </tr>
              </thead>
              <tbody>
                {policyRows.map((p) => (
                  <PolicyRow
                    key={p.id}
                    org={org}
                    policy={p}
                    color={color}
                    canOpen={access.groups !== 'none'}
                  />
                ))}
                {policyRows.length === 0 && (
                  <tr>
                    <td colSpan={4} className={styles.none}>
                      {EMPTY}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>

        <div className={d.menus}>
          <h3 className={layout.sectionLabel}>Web 控制台中可见的菜单</h3>
          <div className={styles.tags}>
            {menus.map((x) => (
              <Tag key={x.label}>
                {x.label}
                {x.readOnly && <span className={styles.chipKind}>只读</span>}
              </Tag>
            ))}
            {menus.length === 0 && <span className={styles.none}>{EMPTY}</span>}
          </div>
        </div>

        {access.policies === 'edit' && (
          <div className={d.effectiveFoot}>
            <span className={layout.spacer} />
            <Link
              to="/o/$org/members/policies/new"
              params={{ org }}
              search={{ subject_type: 'user', subject: m.id }}
              className={buttonClass({ variant: 'secondary' })}
            >
              新建路径策略
            </Link>
          </div>
        )}
      </section>

      <ConfirmDialog
        open={revoking !== null}
        onOpenChange={(o) => {
          if (!o) {
            setRevoking(null);
            revoke.reset();
          }
        }}
        title={revoking ? `收回身份 ${roleName(revoking.role)}？` : ''}
        description={sentence(m.username, '将失去该身份的设置权限')}
        confirmLabel="收回"
        danger
        pending={revoke.isPending}
        error={memberError(revoke.error)}
        onConfirm={() => {
          if (!revoking?.binding_id) return;
          const name = roleName(revoking.role);
          revoke.mutate(
            { path: { org, binding: revoking.binding_id } },
            {
              onSuccess: () => {
                setRevoking(null);
                toast(`已收回身份 ${name}`);
              },
            },
          );
        }}
      />

      <ConfirmDialog
        open={disabling}
        onOpenChange={(o) => {
          if (!o) {
            setDisabling(false);
            disable.reset();
          }
        }}
        title={`停用用户 ${m.username}？`}
        description={sentence(m.username, '将无法登录，已登录的会话立即失效；身份、用户组与路径策略保留。')}
        confirmLabel="停用用户"
        danger
        pending={disable.isPending}
        error={memberError(disable.error)}
        onConfirm={() =>
          disable.mutate(
            { path: { org, user: m.username } },
            {
              onSuccess: () => {
                setDisabling(false);
                toast(`已停用用户 ${m.username}`);
              },
            },
          )
        }
      />

      {canManage && (
        <LoginMethodDialog org={org} member={m} open={changingLogin} onOpenChange={setChangingLogin} />
      )}
    </div>
  );
}

/** What a granted role lets the user view and change. */
function roleScope(
  g: Grant,
  roles: RolesOutputBody | undefined,
  meta: Parameters<typeof permissionSummary>[1],
) {
  if (g.role.builtin) return g.role.id === 'member' ? '' : (builtinRoleScope[g.role.id] ?? '');
  const custom = roles?.custom.find((r) => r.id === g.role.id);
  return custom ? permissionSummary(custom.permissions, meta) : '';
}

function RoleLink({ org, grant, canOpen }: { org: string; grant: Grant; canOpen: boolean }) {
  const name = roleName(grant.role);
  if (!canOpen) return <span className={styles.name}>{name}</span>;
  return (
    <Link
      to="/o/$org/members/roles/$role"
      params={{ org, role: grant.role.id }}
      className={clsx(styles.link, styles.name)}
    >
      {name}
    </Link>
  );
}

function GroupLink({
  org,
  id,
  name,
  canOpen,
  strong,
}: {
  org: string;
  id: string;
  name: string;
  canOpen: boolean;
  strong?: boolean;
}) {
  if (!canOpen) return <span className={strong ? styles.name : undefined}>{name}</span>;
  return (
    <Link
      to="/o/$org/members/groups"
      params={{ org }}
      search={{ group: id }}
      className={clsx(styles.link, strong && styles.name)}
    >
      {name}
    </Link>
  );
}

function SourceCell({
  org,
  via,
  canOpen,
}: {
  org: string;
  via?: { id: string; name: string };
  canOpen: boolean;
}) {
  if (!via) return <>用户自身</>;
  return (
    <>
      用户组 <GroupLink org={org} id={via.id} name={via.name} canOpen={canOpen} strong />
    </>
  );
}

function PolicyRow({
  org,
  policy,
  color,
  canOpen,
}: {
  org: string;
  policy: PolicyGrant;
  color: (project: string, env: string) => string;
  canOpen: boolean;
}) {
  return (
    <tr>
      <th scope="row" className={styles.project}>
        {policy.project.name}
      </th>
      <td>
        <ScopeView scope={policy.scope} color={(env) => color(policy.project.name, env)} />
      </td>
      <td>
        <ActionTags scope={policy.scope} actions={policy.actions} />
      </td>
      <td>
        <SourceCell org={org} via={policy.via} canOpen={canOpen} />
      </td>
    </tr>
  );
}

/** How a user logs in: 本地账号, Authentik 单点登录, or nothing left after the provider was removed. */
function loginMethodText(m: MemberSummary): string {
  if (m.login_method === 'sso') return `${m.idp?.name ?? ''} 单点登录`;
  if (m.login_method === 'none') return '无（身份提供方已移除）';
  return '本地账号';
}
