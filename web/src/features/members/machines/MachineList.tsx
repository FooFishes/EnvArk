import { useSuspenseQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { BadgeCheck, Bot } from 'lucide-react';
import { type MouseEvent, useId, useState } from 'react';
import { listMachineIdentitiesOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { AppRole, AppRoleSecretOutputBody } from '@/api/gen/types.gen';
import { ListPager, useListState } from '@/features/lists/list';
import { tr } from '@/i18n';
import { EMPTY, relativeTime } from '@/lib/format';
import { Button, EmptyState, layout, SearchInput, Tag } from '@/ui';
import { useMembersAccess } from '../access';
import styles from '../Members.module.css';
import { longDate, MembersFrame, matchesFilter, paginate } from '../ui';
import { AppRoleDialog } from './AppRoleDialog';
import { IssuerName } from './IssuerName';
import { appRoleStatus, branchesText } from './labels';
import { MachineLink } from './MachineLink';
import m from './Machines.module.css';
import { SecretDialog } from './SecretDialog';
import { TrustRuleDialog } from './TrustRuleDialog';

export interface MachineListSearch {
  q?: string;
}

/** The status tag of an AppRole: 正常, 9 天后到期, 已过期, 续期次数已用完. */
export function AppRoleStatusTag({ approle }: { approle: AppRole }) {
  const s = appRoleStatus(approle);
  const variant = s.tone === 'bad' ? 'danger' : s.tone === 'soon' ? 'outline' : 'default';
  return <Tag variant={variant}>{s.label}</Tag>;
}

/** 机器身份: AppRoles for Jenkins and envarkd, and the trust rules of OIDC federation. */
export function MachineList({
  org,
  search,
  onSearchChange,
}: {
  org: string;
  search: MachineListSearch;
  onSearchChange: (next: Partial<MachineListSearch>) => void;
}) {
  const navigate = useNavigate();
  const filterId = useId();
  const appRolesId = useId();
  const rulesId = useId();
  const access = useMembersAccess(org);
  const { data } = useSuspenseQuery(listMachineIdentitiesOptions({ path: { org } }));
  const [text, setText] = useState(search.q ?? '');
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<AppRoleSecretOutputBody | null>(null);
  const [adding, setAdding] = useState(false);
  const edit = access.machines === 'edit';
  const createAppRole = (size?: 'lg') => (
    <Button variant="primary" size={size} onClick={() => setCreating(true)}>
      {tr('新建 AppRole')}
    </Button>
  );
  const addRule = (size: 'sm' | 'lg', variant: 'primary' | 'secondary') => (
    <Button size={size} variant={variant} onClick={() => setAdding(true)}>
      {tr('添加信任规则')}
    </Button>
  );

  const approles = data.approles.filter((r) => matchesFilter(text, r.name, r.client_id, ...r.ip_allowlist));
  const rules = data.trust_rules.filter((r) => matchesFilter(text, r.name, r.repository, r.issuer));
  const appRolePage = useListState('approle');
  const rulePage = useListState('rule');
  const appRolesShown = paginate(approles, appRolePage.page);
  const rulesShown = paginate(rules, rulePage.page);

  const open = (e: MouseEvent, go: () => void) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    go();
  };

  return (
    <MembersFrame
      org={org}
      current="machines"
      label={tr('机器身份')}
      action={edit ? createAppRole() : <Tag variant="weak">{tr('只读')}</Tag>}
    >
      <div className={styles.toolbar}>
        <label className="sr-only" htmlFor={filterId}>
          {tr('筛选机器身份')}
        </label>
        <SearchInput
          id={filterId}
          className={styles.filter}
          placeholder={tr('筛选名称、Client ID 或仓库')}
          autoComplete="off"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            onSearchChange({ q: e.target.value || undefined });
          }}
        />
      </div>
      <section className={m.section} aria-labelledby={appRolesId}>
        <div className={m.sectionHead}>
          <h3 id={appRolesId} className={layout.sectionLabel}>
            AppRole
          </h3>
        </div>
        {data.approles.length === 0 ? (
          <EmptyState
            icon={<Bot size={22} strokeWidth={1.8} />}
            title={tr('暂无 AppRole')}
            text={tr('Jenkins 等流水线与 envarkd 用 AppRole 的 Client ID 与 Secret 登录')}
            action={edit ? createAppRole('lg') : undefined}
          />
        ) : (
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w18}>
                    {tr('名称')}
                  </th>
                  <th scope="col" className={styles.w14}>
                    Client ID
                  </th>
                  <th scope="col" className={styles.w20}>
                    {tr('IP 白名单')}
                  </th>
                  <th scope="col" className={styles.w13}>
                    {tr('有效期至')}
                  </th>
                  <th scope="col" className={styles.w10}>
                    {tr('续期次数')}
                  </th>
                  <th scope="col" className={styles.w11}>
                    {tr('最近认证')}
                  </th>
                  <th scope="col" className={styles.w14}>
                    {tr('状态')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {appRolesShown.rows.map((r) => (
                  <tr
                    key={r.id}
                    className={layout.rowLink}
                    onClick={(e) =>
                      open(e, () =>
                        navigate({
                          to: '/o/$org/members/machines/approles/$approle',
                          params: { org, approle: r.id },
                        }),
                      )
                    }
                  >
                    <th scope="row">
                      <MachineLink org={org} id={r.id} name={r.name} kind="approle" />
                    </th>
                    <td className={m.mono}>{r.client_id}</td>
                    <td className={clsx(m.mono, m.clip)} title={r.ip_allowlist.join('\n')}>
                      {r.ip_allowlist.join(tr('、'))}
                    </td>
                    <td>{longDate(r.expires_at)}</td>
                    <td>
                      {r.renewals} / {r.max_renewals}
                    </td>
                    <td className={r.last_auth_at ? undefined : styles.none}>
                      {relativeTime(r.last_auth_at)}
                    </td>
                    <td>
                      <AppRoleStatusTag approle={r} />
                    </td>
                  </tr>
                ))}
                {approles.length === 0 && (
                  <tr>
                    <td colSpan={7} className={styles.none}>
                      {tr('没有匹配的 AppRole')}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
            <ListPager
              page={appRolesShown.current}
              pages={appRolesShown.pages}
              onPage={appRolePage.setPage}
            />
          </div>
        )}
      </section>
      <section className={m.section} aria-labelledby={rulesId}>
        <div className={m.sectionHead}>
          <h3 id={rulesId} className={layout.sectionLabel}>
            {tr('OIDC 联邦认证')}
          </h3>
          <span className={layout.spacer} />
          {edit && data.trust_rules.length > 0 && addRule('sm', 'secondary')}
        </div>
        {data.trust_rules.length === 0 ? (
          <EmptyState
            icon={<BadgeCheck size={22} strokeWidth={1.8} />}
            title={tr('暂无信任规则')}
            text={tr('添加后，GitHub Actions 等流水线用 OIDC 令牌登录，不需要 Secret')}
            action={edit ? addRule('lg', 'primary') : undefined}
          />
        ) : (
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w18}>
                    {tr('信任规则')}
                  </th>
                  <th scope="col" className={styles.w14}>
                    {tr('签发方')}
                  </th>
                  <th scope="col" className={styles.w20}>
                    {tr('仓库')}
                  </th>
                  <th scope="col" className={styles.w17}>
                    {tr('分支')}
                  </th>
                  <th scope="col" className={styles.w13}>
                    {tr('环境')}
                  </th>
                  <th scope="col" className={styles.w11}>
                    {tr('最近认证')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {rulesShown.rows.map((r) => (
                  <tr
                    key={r.id}
                    className={layout.rowLink}
                    onClick={(e) =>
                      open(e, () =>
                        navigate({
                          to: '/o/$org/members/machines/trust-rules/$rule',
                          params: { org, rule: r.id },
                        }),
                      )
                    }
                  >
                    <th scope="row">
                      <MachineLink org={org} id={r.id} name={r.name} kind="oidc" />
                    </th>
                    <td title={r.issuer}>
                      <IssuerName provider={r.provider} />
                    </td>
                    <td className={clsx(m.mono, m.clip)}>{r.repository}</td>
                    <td className={clsx(m.mono, m.clip)}>{branchesText(r.branches)}</td>
                    <td className={r.environment ? m.mono : styles.none}>{r.environment || EMPTY}</td>
                    <td className={r.last_auth_at ? undefined : styles.none}>
                      {relativeTime(r.last_auth_at)}
                    </td>
                  </tr>
                ))}
                {rules.length === 0 && (
                  <tr>
                    <td colSpan={6} className={styles.none}>
                      {tr('没有匹配的信任规则')}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
            <ListPager page={rulesShown.current} pages={rulesShown.pages} onPage={rulePage.setPage} />
          </div>
        )}
      </section>
      {creating && <AppRoleDialog org={org} open onOpenChange={setCreating} onCreated={setCreated} />}
      {created && (
        <SecretDialog
          org={org}
          title={tr('AppRole 已创建')}
          approle={created.approle}
          secret={created.secret}
          onClose={() => setCreated(null)}
        />
      )}
      {adding && <TrustRuleDialog org={org} open onOpenChange={setAdding} />}
    </MembersFrame>
  );
}
