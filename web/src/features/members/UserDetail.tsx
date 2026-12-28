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
import { useReauth } from '@/features/project/Reauth';
import { tr, trNode } from '@/i18n';
import { EMPTY, relativeTime } from '@/lib/format';
import {
  Button,
  buttonClass,
  ConfirmDialog,
  FilterChip,
  identityProduct,
  layout,
  Menu,
  MenuItem,
  ProductName,
  Tag,
  useToast,
} from '@/ui';
import { invalidateMembers, useMembersAccess, useMeta } from './access';
import { EmailRow } from './EmailDialog';
import { memberError } from './errors';
import { builtinRoleNames, builtinRoleScope, grantableBuiltins, mfaText, roleName } from './labels';
import styles from './Members.module.css';
import { visibleMenus } from './menus';
import { permissionSummary } from './permissions';
import { ResetPasswordDialog, useMayResetPassword } from './ResetPasswordDialog';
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
  const [resetting, setResetting] = useState(false);
  const { verifyFirst, dialog: reauthDialog } = useReauth();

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
  // disable one or reset their password.
  const instanceAdmin = m.roles.some((g) => g.role.id === 'instance_admin');
  const canManage =
    access.users === 'edit' && !data.is_self && (!instanceAdmin || Boolean(me?.user.is_instance_admin));
  // An account of several organizations is not one organization's to change.
  const canChangeAccount = canManage && (!m.shared || Boolean(me?.user.is_instance_admin));
  // An organization administrator's password is reset only by another one.
  const mayReset = useMayResetPassword(org, m, canChangeAccount);
  const canReset = canChangeAccount && mayReset;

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
      <section className={clsx(layout.island, d.info)} aria-label={tr('用户信息')} data-surface>
        <div className={d.head}>
          <Avatar name={m.username} large muted={m.disabled} />
          <div className={d.headText}>
            <h2 className={d.title}>{m.username}</h2>
            {(m.email || m.display_name) && <span className={styles.meta}>{m.email || m.display_name}</span>}
          </div>
          {m.disabled ? <Tag variant="weak">{tr('已停用')}</Tag> : <Tag>{tr('正常')}</Tag>}
        </div>
        <dl className={d.attrs}>
          <EmailRow org={org} member={m} canEdit={canChangeAccount} />
          <dt>{tr('登录方式')}</dt>
          <dd className={d.withAction}>
            <LoginMethods member={m} />
            {canReset && (
              <Button
                size="sm"
                variant="link"
                aria-label={m.has_password ? tr('重设密码') : tr('设置密码')}
                onClick={() =>
                  void verifyFirst(tr('重设{user}的密码', { user: m.username }), () => setResetting(true))
                }
              >
                {m.has_password ? tr('重设密码') : tr('设置密码')}
              </Button>
            )}
          </dd>
          <dt>{tr('两步验证||short')}</dt>
          <dd className={m.mfa.length ? undefined : styles.none}>{mfaText(m.mfa) ?? tr('未绑定')}</dd>
          <dt>{tr('加入时间')}</dt>
          <dd>{longDate(m.joined_at)}</dd>
          <dt>{tr('最近登录')}</dt>
          <dd className={m.last_login_at ? undefined : styles.none}>{relativeTime(m.last_login_at)}</dd>
        </dl>
        {canManage && !canChangeAccount && (
          <p className={styles.meta}>{tr('该账号还属于其他组织，邮箱与密码只能由本人或实例管理员修改。')}</p>
        )}
        {sectionError && (
          <p role="alert" className={styles.error}>
            {sectionError}
          </p>
        )}
        <div className={d.section}>
          <SectionHead
            label={tr('身份')}
            action={
              access.roles === 'edit' &&
              roleChoices.length > 0 && (
                <Menu align="end" trigger={<Button size="sm">{tr('授予身份')}</Button>}>
                  {roleChoices.map((r) => (
                    <MenuItem
                      key={r.id}
                      onClick={() => {
                        resetActions();
                        grant.mutate(
                          { path: { org }, body: { role: r.id, subject_type: 'user', subject_id: m.id } },
                          { onSuccess: () => toast(tr('已授予身份 {name}', { name: r.name })) },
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
                    {trNode('来自 {group}', {
                      group: (
                        <GroupLink
                          org={org}
                          id={g.via.id}
                          name={g.via.name}
                          canOpen={access.groups !== 'none'}
                        />
                      ),
                    })}
                  </>
                ) : (
                  tr('用户自身')
                )}
              </span>
              <span className={d.rowAction}>
                {access.roles === 'edit' && g.binding_id && !g.via && (
                  <Button size="sm" variant="dangerText" onClick={() => setRevoking(g)}>
                    {tr('收回')}
                  </Button>
                )}
              </span>
            </div>
          ))}
        </div>
        <div className={d.section}>
          <SectionHead
            label={tr('所属用户组')}
            action={
              access.groups === 'edit' &&
              groupChoices.length > 0 && (
                <Menu align="end" trigger={<Button size="sm">{tr('加入用户组')}</Button>}>
                  {groupChoices.map((g) => (
                    <MenuItem
                      key={g.id}
                      onClick={() => {
                        resetActions();
                        join.mutate(
                          { path: { org, group: g.id }, body: { user: m.username } },
                          { onSuccess: () => toast(tr('已加入用户组 {name}', { name: g.name })) },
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
              <span className={styles.meta}>
                {tr('{memberCount} 名成员', { memberCount: g.member_count })}
              </span>
              <span className={d.rowAction}>
                {access.groups === 'edit' && (
                  <Button
                    size="sm"
                    pending={leave.isPending && leave.variables?.path.group === g.id}
                    onClick={() => {
                      resetActions();
                      leave.mutate(
                        { path: { org, group: g.id, user: m.username } },
                        { onSuccess: () => toast(tr('已移出用户组 {name}', { name: g.name })) },
                      );
                    }}
                  >
                    {tr('移出')}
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
                    { onSuccess: () => toast(tr('已启用用户 {username}', { username: m.username })) },
                  );
                }}
              >
                {tr('启用用户')}
              </Button>
            ) : (
              canManage && (
                <Button variant="dangerText" size="lg" onClick={() => setDisabling(true)}>
                  {tr('停用用户')}
                </Button>
              )
            )}
          </div>
        )}
      </section>
      <section className={clsx(layout.island, d.effective)} aria-labelledby={effectiveId}>
        <div className={d.effectiveHead}>
          <h2 id={effectiveId} className={d.title}>
            {tr('生效权限')}
          </h2>
          <span className={styles.meta}>
            {tr('{roles} 个身份，{policies} 条路径策略', {
              roles: m.roles.length,
              policies: data.policies.length,
            })}
          </span>
          <span className={layout.spacer} />
          <FilterChip pressed={source === 'all'} onClick={() => setSource('all')}>
            {tr('全部（{count}）', { count: m.roles.length + data.policies.length })}
          </FilterChip>
          <FilterChip pressed={source === 'self'} onClick={() => setSource('self')}>
            {tr('用户自身（{selfCount}）', { selfCount })}
          </FilterChip>
          <FilterChip pressed={source === 'group'} onClick={() => setSource('group')}>
            {tr('来自用户组（{groupCount}）', { groupCount })}
          </FilterChip>
        </div>
        <div className={d.block}>
          <h3 className={clsx(layout.sectionLabel, d.blockLabel)}>
            {tr('身份（{count}）', { count: roleRows.length })}
          </h3>
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w36}>
                    {tr('名称')}
                  </th>
                  <th scope="col" className={styles.w40}>
                    {tr('可查看与可修改的设置项')}
                  </th>
                  <th scope="col" className={styles.w24}>
                    {tr('来源')}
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
          <h3 className={clsx(layout.sectionLabel, d.blockLabel)}>
            {tr('路径策略（{count}）', { count: policyRows.length })}
          </h3>
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w16}>
                    {tr('项目')}
                  </th>
                  <th scope="col" className={styles.w20}>
                    {tr('授权范围')}
                  </th>
                  <th scope="col" className={styles.w40}>
                    {tr('动作权限')}
                  </th>
                  <th scope="col" className={styles.w24}>
                    {tr('来源')}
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
          <h3 className={layout.sectionLabel}>{tr('Web 控制台中可见的菜单')}</h3>
          <div className={styles.tags}>
            {menus.map((x) => (
              <Tag key={x.label}>
                {x.label}
                {x.readOnly && <span className={styles.chipKind}>{tr('只读')}</span>}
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
              {tr('新建路径策略')}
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
        title={revoking ? tr('收回身份 {role}？', { role: roleName(revoking.role) }) : ''}
        description={tr('{name}将失去该身份的设置权限', { name: m.username })}
        confirmLabel={tr('收回')}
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
                toast(tr('已收回身份 {name}', { name }));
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
        title={tr('停用用户 {username}？', { username: m.username })}
        description={
          m.shared
            ? tr('{user}将无法进入本组织，在其他组织中不受影响；身份、用户组与路径策略保留。', {
                user: m.username,
              })
            : tr('{user}将无法登录，已登录的会话立即失效；身份、用户组与路径策略保留。', {
                user: m.username,
              })
        }
        confirmLabel={tr('停用用户')}
        danger
        pending={disable.isPending}
        error={memberError(disable.error)}
        onConfirm={() =>
          disable.mutate(
            { path: { org, user: m.username } },
            {
              onSuccess: () => {
                setDisabling(false);
                toast(tr('已停用用户 {username}', { username: m.username }));
              },
            },
          )
        }
      />
      {canReset && <ResetPasswordDialog org={org} member={m} open={resetting} onOpenChange={setResetting} />}
      {reauthDialog}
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
  if (!via) return <>{tr('用户自身')}</>;
  return (
    <>
      {trNode('用户组 {group}', {
        group: <GroupLink org={org} id={via.id} name={via.name} canOpen={canOpen} strong />,
      })}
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

/** How a user logs in: 密码, Authentik; or not yet, until the first login with their email. */
function LoginMethods({ member: m }: { member: MemberSummary }) {
  if (!m.has_password && m.identities.length === 0)
    return <span className={styles.none}>{tr('尚未登录')}</span>;
  return (
    <span className={d.logins}>
      {m.has_password && <span>{tr('密码')}</span>}
      {m.identities.map((i) => (
        <ProductName key={i.id} product={identityProduct(i.name)}>
          {i.name}
        </ProductName>
      ))}
    </span>
  );
}
