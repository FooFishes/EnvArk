import { useMutation, useQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { ArrowRightLeft, BadgeCheck, Bot, TriangleAlert } from 'lucide-react';
import { type ReactNode, useState } from 'react';
import {
  allowAgentMutation,
  denyAgentMutation,
  getAgentAuthorizationOptions,
  getMeOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { AgentAuthorizationOutputBody, OrgRef } from '@/api/gen/types.gen';
import { EntryPage, ErrorBanner, entryStyles } from '@/features/entry/EntryLayout';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { agentProduct, Button, buttonClass, Mark, NativeSelect, ProductLogo, UserTile } from '@/ui';
import styles from './agents.module.css';
import { NO_SCOPE, nothingChosen, ScopeFields, scopeBody } from './ScopeFields';

/**
 * Where an agent sends the user to be let in over MCP: what it is, and the
 * organization, projects and environments it may work in. `error` says why
 * the server refused the agent before there was anything to ask.
 */
export function AuthorizePage({ request, error }: { request?: string; error?: string }) {
  if (!request)
    return (
      <EntryPage>
        <Heading title={tr('无法连接此 Agent')} subtitle={error ? messageFor(error) : tr('授权请求已过期')} />
        <p className={styles.hint}>{tr('回到 Agent 重新发起连接')}</p>
      </EntryPage>
    );
  return (
    <EntryPage plain>
      <Request request={request} />
    </EntryPage>
  );
}

export function Heading({ title, subtitle }: { title: string; subtitle?: ReactNode }) {
  return (
    <div className={entryStyles.heading}>
      <h1 className={entryStyles.title}>{title}</h1>
      {subtitle && <p className={entryStyles.subtitle}>{subtitle}</p>}
    </div>
  );
}

/** The agent: its product's logo only where the server verified the host it comes from. */
export function AgentIcon({ host, size = 20 }: { host?: string; size?: number }) {
  const product = agentProduct(host);
  return product ? (
    <ProductLogo product={product} size={size} />
  ) : (
    <Bot size={size} strokeWidth={1.8} aria-hidden />
  );
}

/** The agent and EnvArk side by side, and what this page says about them. */
function Intro({ host, title, children }: { host?: string; title: string; children?: ReactNode }) {
  return (
    <div className={styles.intro}>
      <div className={styles.meeting} aria-hidden>
        <span className={styles.party}>
          <AgentIcon host={host} size={26} />
        </span>
        <ArrowRightLeft size={16} strokeWidth={2} />
        <span className={styles.party}>
          <Mark size={30} />
        </span>
      </div>
      <h1 className={entryStyles.title}>{title}</h1>
      {children}
    </div>
  );
}

function Request({ request }: { request: string }) {
  const { data: me } = useQuery(getMeOptions());
  const { data, isPending, error } = useQuery({
    ...getAgentAuthorizationOptions({ path: { request } }),
    retry: false,
    refetchOnWindowFocus: false,
  });
  const [leaving, setLeaving] = useState<{ to: string; allowed: boolean }>();

  if (error)
    return (
      <Intro title={tr('无法连接此 Agent')}>
        <p className={styles.origin}>{errorMessage(error)}</p>
        <p className={styles.hint}>{tr('回到 Agent 重新发起连接')}</p>
      </Intro>
    );
  if (isPending || !me)
    return (
      <Intro title={tr('连接 Agent')}>
        <p className={styles.origin} role="status">
          {tr('正在读取授权请求')}
        </p>
      </Intro>
    );
  if (leaving)
    return (
      <>
        <Intro host={data.host} title={leaving.allowed ? tr('已允许') : tr('已拒绝')}>
          <p className={styles.origin}>
            {tr('正在返回 {name}，没有自动返回时点击下方按钮', { name: data.name })}
          </p>
        </Intro>
        <a href={leaving.to} className={buttonClass({ variant: 'primary', size: 'lg' })}>
          {tr('返回 {name}', { name: data.name })}
        </a>
      </>
    );
  return (
    <Consent
      request={request}
      agent={data}
      orgs={me.orgs}
      username={me.user.username}
      onAnswered={(to, allowed) => {
        setLeaving({ to, allowed });
        window.location.assign(to);
      }}
    />
  );
}

function Consent({
  request,
  agent,
  orgs,
  username,
  onAnswered,
}: {
  request: string;
  agent: AgentAuthorizationOutputBody;
  orgs: OrgRef[];
  username: string;
  onAnswered: (redirectTo: string, allowed: boolean) => void;
}) {
  const [org, setOrg] = useState(orgs[0]?.slug ?? '');
  const [scope, setScope] = useState(NO_SCOPE);
  const [missing, setMissing] = useState(false);
  const path = { request };
  const allow = useMutation({ ...allowAgentMutation(), onSuccess: (r) => onAnswered(r.redirect_to, true) });
  const deny = useMutation({ ...denyAgentMutation(), onSuccess: (r) => onAnswered(r.redirect_to, false) });
  const failed = allow.error ?? deny.error;
  const name = agent.name;

  return (
    <>
      <Intro host={agent.host} title={tr('允许 {name} 访问 EnvArk？', { name })}>
        <p className={styles.origin}>
          {agent.host ? (
            <>
              <span className={entryStyles.mono}>{agent.host}</span>
              <BadgeCheck size={14} strokeWidth={2.2} aria-hidden />
              {tr('已验证')}
            </>
          ) : (
            tr('未验证，名称由对方自己填写')
          )}
        </p>
      </Intro>
      {failed && <ErrorBanner>{errorMessage(failed)}</ErrorBanner>}
      {(agent.local || !agent.host) && (
        <p className={styles.caution}>
          <TriangleAlert size={15} strokeWidth={2.1} aria-hidden />
          <span>
            {agent.local
              ? tr('授权会交给这台电脑上的程序。只有刚刚由你自己发起了连接，才应允许')
              : tr('只有刚刚由你自己在 {host} 发起了连接，才应允许', { host: agent.redirect_host })}
          </span>
        </p>
      )}

      {orgs.length === 0 ? (
        <p className={styles.hint}>{tr('当前账号不属于任何组织，没有可授权的项目')}</p>
      ) : (
        <>
          <div className={clsx(styles.group, styles.account)}>
            <span className={styles.who}>
              <UserTile name={username} />
              {tr('以 {username} 的身份', { username })}
            </span>
            {orgs.length > 1 ? (
              <NativeSelect
                fit="md"
                aria-label={tr('组织')}
                value={org}
                onChange={(e) => {
                  setOrg(e.target.value);
                  setScope({ ...scope, chosen: new Map() });
                }}
              >
                {orgs.map((o) => (
                  <option key={o.slug} value={o.slug}>
                    {o.name}
                  </option>
                ))}
              </NativeSelect>
            ) : (
              <span className={styles.who}>{orgs[0]?.name}</span>
            )}
          </div>
          <ScopeFields
            key={org}
            org={org}
            value={scope}
            onChange={(next) => {
              setScope(next);
              setMissing(false);
            }}
            asksWrite={agent.asks_write}
            missing={missing}
          />
        </>
      )}

      <div className={styles.actions}>
        <Button
          variant="secondary"
          size="lg"
          pending={deny.isPending}
          disabled={allow.isPending}
          onClick={() => deny.mutate({ path })}
        >
          {tr('拒绝')}
        </Button>
        <Button
          variant="primary"
          size="lg"
          pending={allow.isPending}
          disabled={deny.isPending || orgs.length === 0}
          onClick={() => {
            if (nothingChosen(scope)) return setMissing(true);
            allow.mutate({
              path,
              body: { org, ...scopeBody(scope) },
            });
          }}
        >
          {tr('允许')}
        </Button>
      </div>
      <p className={styles.terms}>
        {tr('允许后返回 {host}', { host: agent.redirect_host })}
        <br />
        {tr('授权 {days} 天后到期，可随时在个人设置里修改或撤销', { days: agent.grant_days })}
      </p>
    </>
  );
}
