import { useMutation, useQuery } from '@tanstack/react-query';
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
import { agentProduct, Button, buttonClass, Field, Mark, NativeSelect, ProductLogo } from '@/ui';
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
    <EntryPage wide>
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
      <>
        <Heading title={tr('无法连接此 Agent')} subtitle={errorMessage(error)} />
        <p className={styles.hint}>{tr('回到 Agent 重新发起连接')}</p>
      </>
    );
  if (isPending || !me)
    return (
      <>
        <Heading title={tr('连接 Agent')} />
        <p className={entryStyles.subtitle} role="status">
          {tr('正在读取授权请求')}
        </p>
      </>
    );
  if (leaving)
    return (
      <>
        <Heading
          title={leaving.allowed ? tr('已允许') : tr('已拒绝')}
          subtitle={tr('正在返回 {name}，没有自动返回时点击下方按钮', { name: data.name })}
        />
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
      <div className={styles.meeting} aria-hidden>
        <span className={styles.party}>
          <AgentIcon host={agent.host} size={26} />
        </span>
        <ArrowRightLeft size={16} strokeWidth={2} />
        <span className={styles.party}>
          <Mark size={30} />
        </span>
      </div>
      <Heading
        title={tr('允许 {name} 访问 EnvArk？', { name })}
        subtitle={tr('它将以 {username} 的身份操作，看不到任何密钥的值', { username })}
      />
      {failed && <ErrorBanner>{errorMessage(failed)}</ErrorBanner>}

      <dl className={entryStyles.props}>
        <dt>{tr('来源')}</dt>
        <dd>
          {agent.host ? (
            <span className={styles.verified}>
              <span className={entryStyles.mono}>{agent.host}</span>
              <BadgeCheck size={14} strokeWidth={2.2} aria-hidden />
              {tr('已验证')}
            </span>
          ) : (
            tr('未验证，名称由对方自己填写')
          )}
        </dd>
        <dt>{tr('授权后返回')}</dt>
        <dd className={entryStyles.mono}>{agent.redirect_host}</dd>
      </dl>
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
          {orgs.length > 1 && (
            <Field label={tr('组织')}>
              {({ id }) => (
                <NativeSelect
                  id={id}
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
              )}
            </Field>
          )}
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
      <p className={styles.hint}>
        {tr('授权 {days} 天后到期，可随时在个人设置里撤销', { days: agent.grant_days })}
      </p>
    </>
  );
}
