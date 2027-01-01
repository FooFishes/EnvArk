import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { ArrowUpRight } from 'lucide-react';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import {
  connectGitHubRepositoriesMutation,
  finishGitHubAppRegistrationMutation,
  finishGitHubAuthorizationMutation,
  getGitHubAppQueryKey,
  listGitHubRepositoriesQueryKey,
  startGitHubAuthorizationMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { GitHubAuthorizedOutputBody } from '@/api/gen/types.gen';
import { EntryPage, ErrorBanner, entryStyles } from '@/features/entry/EntryLayout';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, Checkbox, SearchInput, Tag, useToast } from '@/ui';
import { type GitHubReturnSearch, rememberedOrg, rememberOrg } from './flow';
import styles from './GitHub.module.css';

/** Runs once, although effects may run twice: states are single-use. */
function useOnce(ready: boolean, run: () => void) {
  const done = useRef(false);
  useEffect(() => {
    if (!ready || done.current) return;
    done.current = true;
    run();
  });
}

function Shell({ title, subtitle, children }: { title: string; subtitle?: string; children?: ReactNode }) {
  return (
    <EntryPage>
      <div className={entryStyles.heading}>
        <h1 className={entryStyles.title}>{title}</h1>
        {subtitle && (
          <p className={entryStyles.subtitle} role="status">
            {subtitle}
          </p>
        )}
      </div>
      {children}
    </EntryPage>
  );
}

function BackButton({ to }: { to: 'instance' | 'sync' }) {
  const navigate = useNavigate();
  const org = rememberedOrg();
  return (
    <Button
      variant="primary"
      size="lg"
      onClick={() => {
        if (!org) void navigate({ to: '/', replace: true });
        else if (to === 'instance')
          void navigate({ to: '/o/$org/instance/github', params: { org }, replace: true });
        else void navigate({ to: '/o/$org/sync', params: { org }, replace: true });
      }}
    >
      {tr('返回 EnvArk')}
    </Button>
  );
}

/** Where GitHub returns after the app was created: stores it. */
export function RegisteredPage({ search: { state, code } }: { search: GitHubReturnSearch }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const usable = Boolean(state && code);
  const finish = useMutation({
    ...finishGitHubAppRegistrationMutation(),
    onSuccess: async (r) => {
      qc.setQueryData(getGitHubAppQueryKey(), r);
      toast(tr('已创建 GitHub App'));
      const org = rememberedOrg();
      if (org) await navigate({ to: '/o/$org/instance/github', params: { org }, replace: true });
      else await navigate({ to: '/', replace: true });
    },
  });
  useOnce(usable, () => finish.mutate({ body: { state: state ?? '', code: code ?? '' } }));

  const failure = !usable
    ? tr('GitHub 没有完成创建')
    : finish.isError
      ? errorMessage(finish.error)
      : undefined;
  return (
    <Shell title={tr('创建 GitHub App')} subtitle={failure ? undefined : tr('正在保存 GitHub App')}>
      {failure && (
        <>
          <ErrorBanner>{failure}</ErrorBanner>
          <BackButton to="instance" />
        </>
      )}
    </Shell>
  );
}

/** Where GitHub returns after the app was installed: goes on to picking repositories. */
export function InstalledPage({ search }: { search: GitHubReturnSearch }) {
  const org = rememberedOrg();
  const requested = search.setup_action === 'request';
  const go = Boolean(org) && !requested;
  const start = useMutation({
    ...startGitHubAuthorizationMutation(),
    onSuccess: (r) => window.location.assign(r.url),
  });
  useOnce(go, () => start.mutate({ path: { org: org ?? '' } }));

  if (requested)
    return (
      <Shell title={tr('等待批准')} subtitle={tr('GitHub 组织的所有者批准安装后，再回来连接仓库')}>
        <BackButton to="sync" />
      </Shell>
    );
  if (!org)
    return (
      <Shell title={tr('已安装 GitHub App')} subtitle={tr('在「同步与轮换」的「GitHub 仓库」中连接仓库')}>
        <BackButton to="sync" />
      </Shell>
    );
  return (
    <Shell title={tr('连接 GitHub 仓库')} subtitle={start.isError ? undefined : tr('正在读取仓库')}>
      {start.isError && (
        <>
          <ErrorBanner>{errorMessage(start.error)}</ErrorBanner>
          <BackButton to="sync" />
        </>
      )}
    </Shell>
  );
}

/** Where GitHub returns after the user authorized the app: picks the repositories to connect. */
export function AuthorizedPage({ search: { state, code, error } }: { search: GitHubReturnSearch }) {
  const usable = Boolean(state && code && !error);
  const finish = useMutation(finishGitHubAuthorizationMutation());
  useOnce(usable, () => finish.mutate({ body: { state: state ?? '', code: code ?? '' } }));

  if (finish.data) return <Pick offer={finish.data} />;
  const failure = !usable
    ? error === 'access_denied'
      ? tr('已在 GitHub 拒绝授权')
      : tr('GitHub 没有完成授权')
    : finish.isError
      ? errorMessage(finish.error)
      : undefined;
  return (
    <Shell title={tr('连接 GitHub 仓库')} subtitle={failure ? undefined : tr('正在读取仓库')}>
      {failure && (
        <>
          <ErrorBanner>{failure}</ErrorBanner>
          <BackButton to="sync" />
        </>
      )}
    </Shell>
  );
}

/** From this many repositories on, a filter stands above the list. */
const FILTER_FROM = 8;

function Pick({ offer }: { offer: GitHubAuthorizedOutputBody }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const [chosen, setChosen] = useState<ReadonlySet<number>>(new Set());
  const [filter, setFilter] = useState('');
  const path = { org: offer.org };
  const connect = useMutation({
    ...connectGitHubRepositoriesMutation(),
    onSuccess: async () => {
      toast(tr('已连接 {count} 个仓库', { count: chosen.size }));
      await qc.invalidateQueries({ queryKey: listGitHubRepositoriesQueryKey({ path }) });
      await navigate({ to: '/o/$org/sync', params: path, replace: true });
    },
  });
  const repos = offer.repositories;
  const shown = repos.filter((r) => r.name.toLowerCase().includes(filter.trim().toLowerCase()));
  const toggle = (id: number, on: boolean) => {
    const next = new Set(chosen);
    if (on) next.add(id);
    else next.delete(id);
    setChosen(next);
  };

  const install = (
    <a className={styles.link} href={offer.install_url} onClick={() => rememberOrg(offer.org)}>
      {repos.length === 0 ? tr('在 GitHub 上安装') : tr('在 GitHub 上添加仓库')}
      <ArrowUpRight size={14} strokeWidth={2} aria-hidden />
    </a>
  );
  return (
    <EntryPage wide>
      <div className={entryStyles.heading}>
        <h1 className={entryStyles.title}>{tr('连接 GitHub 仓库')}</h1>
        <p className={entryStyles.subtitle}>
          {tr('{org} 中能管理同步目标的用户，都可以把密钥同步到所选仓库', { org: offer.org_name })}
        </p>
      </div>
      {connect.isError && <ErrorBanner>{errorMessage(connect.error)}</ErrorBanner>}
      {repos.length === 0 ? (
        <p className={styles.intro}>
          {tr('还没有可连接的仓库。先在 GitHub 上安装此 App 并选择仓库，你需要是这些仓库的管理员。')}
        </p>
      ) : (
        <>
          {repos.length >= FILTER_FROM && (
            <SearchInput
              aria-label={tr('筛选仓库')}
              placeholder={tr('筛选仓库')}
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
          )}
          <ul className={styles.repos} aria-label={tr('仓库')}>
            {shown.map((r) => (
              <li key={r.id} className={styles.repo}>
                <Checkbox
                  checked={r.connected || chosen.has(r.id)}
                  disabled={r.connected}
                  onCheckedChange={(on) => toggle(r.id, on)}
                  label={<span className={styles.repoName}>{r.name}</span>}
                />
                {r.connected && <Tag variant="weak">{tr('已连接')}</Tag>}
              </li>
            ))}
            {shown.length === 0 && <li className={styles.repo}>{tr('没有匹配的仓库')}</li>}
          </ul>
          <p className={styles.hint}>{tr('只列出已安装此 App、并且你是管理员的仓库')}</p>
        </>
      )}
      <div className={styles.actions}>
        {install}
        {repos.length > 0 && (
          <Button
            variant="primary"
            size="lg"
            disabled={chosen.size === 0}
            pending={connect.isPending}
            onClick={() =>
              connect.mutate({
                path,
                body: { authorization: offer.authorization, repositories: [...chosen] },
              })
            }
          >
            {tr('连接')}
          </Button>
        )}
      </div>
    </EntryPage>
  );
}
