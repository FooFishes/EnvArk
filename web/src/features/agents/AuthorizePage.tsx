import { useMutation, useQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { ArrowRightLeft, BadgeCheck, Bot, TriangleAlert } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import {
  allowAgentMutation,
  denyAgentMutation,
  getAgentAuthorizationOptions,
  getMeOptions,
  listProjectsOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { AgentAuthorizationOutputBody, OrgRef, ProjectSummary } from '@/api/gen/types.gen';
import { EntryPage, ErrorBanner, entryStyles } from '@/features/entry/EntryLayout';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import {
  agentProduct,
  Button,
  buttonClass,
  Checkbox,
  envClass,
  Field,
  Mark,
  NativeSelect,
  ProductLogo,
  Reveal,
  SearchInput,
} from '@/ui';
import styles from './agents.module.css';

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

/** Chosen environments by project: null for all of them, later ones included. */
type Chosen = ReadonlyMap<string, string[] | null>;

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
  const [all, setAll] = useState(false);
  const [chosen, setChosen] = useState<Chosen>(new Map());
  const [write, setWrite] = useState(false);
  const [manage, setManage] = useState(false);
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
                    setChosen(new Map());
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
          <Projects
            key={org}
            org={org}
            all={all}
            onAll={(next) => {
              setAll(next);
              setMissing(false);
            }}
            chosen={chosen}
            onChange={(next) => {
              setChosen(next);
              setMissing(false);
            }}
            error={missing ? tr('至少选择一个项目') : undefined}
          />
          <div className={styles.block}>
            <span className={styles.label}>{tr('权限')}</span>
            <ul className={styles.rights}>
              <li>{tr('查看项目、环境、键名和改动记录')}</li>
            </ul>
            {agent.asks_write && (
              <div className={styles.write}>
                <Checkbox checked={write} onCheckedChange={setWrite} label={tr('允许写入')} />
                <span className={styles.hint}>
                  {tr('新建环境、文件夹和密钥，修改密钥；密钥的值由你在网页里填写，或由服务端随机生成')}
                </span>
              </div>
            )}
            <div className={styles.write}>
              <Checkbox
                checked={all && manage}
                disabled={!all}
                onCheckedChange={setManage}
                label={tr('允许管理组织')}
              />
              <span className={styles.hint}>
                {all
                  ? tr('成员、身份与策略、审计和设置；实例管理员还包括实例设置。未允许写入时只能查看')
                  : tr('需要选择全部项目')}
              </span>
            </div>
            {(write || (all && manage)) && (
              <p className={styles.hint}>
                {tr('删除、回滚、审批、权限改动和涉及机密的操作，每次都由你在网页里确认')}
              </p>
            )}
          </div>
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
            if (!all && chosen.size === 0) return setMissing(true);
            allow.mutate({
              path,
              body: {
                org,
                write,
                manage: all && manage,
                projects: all
                  ? null
                  : [...chosen].map(([project, environments]) => ({ project, environments })),
              },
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

/** From this many projects on, a filter stands above the list. */
const FILTER_FROM = 8;

/** Every project of the organization, or the ones picked from the list. */
function Projects({
  org,
  all,
  onAll,
  chosen,
  onChange,
  error,
}: {
  org: string;
  all: boolean;
  onAll: (all: boolean) => void;
  chosen: Chosen;
  onChange: (next: Chosen) => void;
  error?: string;
}) {
  const labelId = useId();
  const scopeName = useId();
  const [filter, setFilter] = useState('');
  const { data, isPending, error: failed } = useQuery(listProjectsOptions({ path: { org } }));
  const projects = (data?.projects ?? []).filter((p) => p.environments.length > 0);
  const wanted = filter.trim().toLowerCase();
  const shown = projects.filter((p) => `${p.name} ${p.display_name}`.toLowerCase().includes(wanted));

  const set = (project: string, envs: string[] | null | undefined) => {
    const next = new Map(chosen);
    if (envs === undefined) next.delete(project);
    else next.set(project, envs);
    onChange(next);
  };

  return (
    <fieldset className={styles.block} aria-labelledby={labelId}>
      <div className={styles.blockHead}>
        <span id={labelId} className={styles.label}>
          {tr('可访问的项目')}
        </span>
        {!all && chosen.size > 0 && (
          <span className={styles.hint}>{tr('已选 {count} 个', { count: chosen.size })}</span>
        )}
      </div>
      <div className={styles.scopes}>
        {[false, true].map((whole) => (
          <label key={String(whole)} className={styles.scope}>
            <input type="radio" name={scopeName} checked={all === whole} onChange={() => onAll(whole)} />
            {whole ? tr('全部项目') : tr('指定项目')}
          </label>
        ))}
      </div>
      {all && (
        <p className={styles.hint}>
          {tr('你在此组织能访问的所有项目和环境，包括以后新建的；你的权限变化时随之变化')}
        </p>
      )}
      {!all && projects.length >= FILTER_FROM && (
        <SearchInput
          aria-label={tr('搜索项目')}
          placeholder={tr('搜索项目')}
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
      )}
      {!all && failed && <p className={styles.error}>{errorMessage(failed)}</p>}
      {!all && !isPending && !failed && shown.length === 0 && (
        <p className={styles.hint}>{wanted ? tr('没有匹配的项目') : tr('此组织没有可授权的项目')}</p>
      )}
      {!all && shown.length > 0 && (
        <ul className={styles.projects}>
          {shown.map((p) => (
            <ProjectChoice
              key={p.name}
              project={p}
              chosen={chosen.get(p.name)}
              onChange={(envs) => set(p.name, envs)}
            />
          ))}
        </ul>
      )}
      {error && (
        <p role="alert" className={styles.error}>
          {error}
        </p>
      )}
    </fieldset>
  );
}

function ProjectChoice({
  project,
  chosen,
  onChange,
}: {
  project: ProjectSummary;
  chosen: string[] | null | undefined;
  onChange: (envs: string[] | null | undefined) => void;
}) {
  const on = chosen !== undefined;
  const toggle = (env: string) => {
    if (!chosen) return onChange([env]);
    const next = chosen.includes(env) ? chosen.filter((e) => e !== env) : [...chosen, env];
    onChange(next.length > 0 ? next : undefined);
  };
  return (
    <li className={styles.project}>
      <Checkbox
        checked={on}
        onCheckedChange={(c) => onChange(c ? null : undefined)}
        label={
          <span className={styles.projectName}>
            <span className={entryStyles.mono}>{project.name}</span>
            {project.display_name && <span className={styles.hint}>{project.display_name}</span>}
          </span>
        }
      />
      <Reveal show={on} gap={8}>
        {/* biome-ignore lint/a11y/useSemanticElements: a labelled row of toggles inside the project's fieldset */}
        <div className={styles.envs} role="group" aria-label={tr('{name} 的环境', { name: project.name })}>
          <button
            type="button"
            className={styles.env}
            aria-pressed={chosen === null}
            title={tr('包含以后新建的环境')}
            onClick={() => onChange(null)}
          >
            {tr('全部环境')}
          </button>
          {project.environments.map((e) => (
            <button
              key={e.name}
              type="button"
              className={clsx(styles.env, styles.named, envClass(e.color))}
              aria-pressed={chosen?.includes(e.name) ?? false}
              onClick={() => toggle(e.name)}
            >
              {e.name}
            </button>
          ))}
        </div>
      </Reveal>
    </li>
  );
}
