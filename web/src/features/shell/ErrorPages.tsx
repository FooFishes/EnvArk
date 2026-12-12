import { useQueryClient } from '@tanstack/react-query';
import { useNavigate, useParams, useRouter, useRouterState } from '@tanstack/react-router';
import { CircleAlert, Lock, SearchX, WifiOff } from 'lucide-react';
import { type ReactNode, useContext } from 'react';
import { ApiError } from '@/api/client';
import { getOrgAccessQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import { errorMessage } from '@/lib/errors';
import { Button, EmptyState, layout } from '@/ui';
import { AppShell, ShellContext } from './AppShell';
import shellStyles from './AppShell.module.css';
import styles from './ErrorPages.module.css';
import { TopBar } from './TopBar';

const iconProps = { size: 22, strokeWidth: 1.8 } as const;

/* Standalone pages, outside an organization ----------------------------- */

function Standalone({
  icon,
  title,
  text,
  retry,
}: {
  icon: ReactNode;
  title: string;
  text?: string;
  retry?: () => void;
}) {
  const navigate = useNavigate();
  return (
    <main className={styles.page}>
      <section className={`${styles.card} ${layout.island}`} aria-label={title} data-surface>
        <EmptyState
          icon={icon}
          title={title}
          text={text}
          action={
            <div className={styles.actions}>
              {retry ? (
                <Button variant="primary" size="lg" onClick={retry}>
                  重试
                </Button>
              ) : (
                <Button variant="secondary" size="lg" onClick={() => navigate({ to: '/' })}>
                  返回首页
                </Button>
              )}
            </div>
          }
        />
      </section>
    </main>
  );
}

export function NotFoundPage() {
  return <Standalone icon={<SearchX {...iconProps} />} title="资源不存在" text="链接有误，或对象已被删除" />;
}

export function ErrorPage({ error }: { error: unknown }) {
  const router = useRouter();
  const retry = () => void router.invalidate();
  if (error instanceof ApiError) {
    if (error.status === 403) return <Standalone icon={<Lock {...iconProps} />} title="无权访问" />;
    if (error.status === 404) return <NotFoundPage />;
    if (error.status === 0)
      return <Standalone icon={<WifiOff {...iconProps} />} title="无法连接服务端" retry={retry} />;
  }
  return <Standalone icon={<CircleAlert {...iconProps} />} title={errorMessage(error)} retry={retry} />;
}

/* Pages inside an organization, drawn in the shell ---------------------- */

const sections: Record<string, string> = {
  projects: '密钥',
  certs: '证书',
  kms: 'KMS',
  sync: '同步与轮换',
  approvals: '审批',
  audit: '审计日志',
  members: '成员与权限',
  settings: '组织设置',
  instance: '实例设置',
  profile: '个人设置',
};

interface Place {
  /** What the top bar shows. */
  title: ReactNode;
  /** The menu the page belongs to, when known. */
  menu?: string;
  project?: string;
}

/** Names the page a path points to, for the top bar of an error page. */
function placeOf(pathname: string, org: string): Place {
  const rest = pathname.slice(`/o/${org}`.length).split('/').filter(Boolean).map(decodeURIComponent);
  const [section = '', project] = rest;
  if (section === 'projects' && project) {
    return { title: <span className={shellStyles.titleMono}>{project}</span>, project };
  }
  const menu = sections[section];
  if (menu) return { title: menu, menu };
  return { title: <span className={shellStyles.titleMono}>{rest.join('/') || section}</span> };
}

function usePlace(org: string): Place {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  return placeOf(pathname, org);
}

/** Top bar and one island with the state, inside the shell (adding it when missing). */
function InShell({
  org,
  title,
  icon,
  heading,
  text,
  action,
}: {
  org: string;
  title: ReactNode;
  icon: ReactNode;
  heading: string;
  text?: string;
  action: ReactNode;
}) {
  const inShell = useContext(ShellContext);
  const body = (
    <>
      <TopBar org={org} title={title} />
      <section className={`${layout.island} ${styles.state}`} aria-label={heading} data-surface>
        <EmptyState icon={icon} title={heading} text={text} action={action} />
      </section>
    </>
  );
  return inShell ? body : <AppShell org={org}>{body}</AppShell>;
}

function BackButton({ org, children }: { org: string; children: string }) {
  const navigate = useNavigate();
  return (
    <Button
      variant="secondary"
      size="lg"
      onClick={() => navigate({ to: '/o/$org/projects', params: { org } })}
    >
      {children}
    </Button>
  );
}

function OrgNotFound({ org }: { org: string }) {
  const place = usePlace(org);
  return (
    <InShell
      org={org}
      title={place.title}
      icon={<SearchX {...iconProps} />}
      heading="资源不存在"
      text={place.project ? `项目 ${place.project} 不存在或已被删除` : '链接有误，或对象已被删除'}
      action={<BackButton org={org}>返回项目列表</BackButton>}
    />
  );
}

function OrgDenied({ org }: { org: string }) {
  const place = usePlace(org);
  const text = place.project
    ? `当前身份没有项目 ${place.project} 的访问权限`
    : place.menu
      ? `当前身份没有「${place.menu}」的查看权限`
      : '当前身份没有查看权限';
  return (
    <InShell
      org={org}
      title={place.title}
      icon={<Lock {...iconProps} />}
      heading="无权访问"
      text={text}
      action={<BackButton org={org}>返回密钥</BackButton>}
    />
  );
}

function OrgFailed({ org, error }: { org: string; error: unknown }) {
  const place = usePlace(org);
  const router = useRouter();
  const offline = error instanceof ApiError && error.status === 0;
  return (
    <InShell
      org={org}
      title={place.title}
      icon={offline ? <WifiOff {...iconProps} /> : <CircleAlert {...iconProps} />}
      // While offline the notice under the top bar already names the cause.
      heading={offline ? '页面未能加载' : errorMessage(error)}
      action={
        <Button variant="secondary" size="lg" onClick={() => void router.invalidate()}>
          重试
        </Button>
      }
    />
  );
}

function useOrgParam(): string | undefined {
  const params = useParams({ strict: false }) as { org?: string };
  return params.org;
}

/** 资源不存在 for a path inside an organization, drawn in the shell. */
export function OrgNotFoundPage() {
  const org = useOrgParam();
  return org ? <OrgNotFound org={org} /> : <NotFoundPage />;
}

/**
 * Errors inside an organization: 无权访问, 资源不存在 or the cause, drawn in
 * the shell. When the organization itself could not be loaded there is no
 * shell to draw, so the standalone page is used.
 */
export function OrgErrorPage({ error }: { error: unknown }) {
  const org = useOrgParam();
  const qc = useQueryClient();
  const known = org !== undefined && qc.getQueryData(getOrgAccessQueryKey({ path: { org } })) !== undefined;
  if (!org || !known) return <ErrorPage error={error} />;
  if (error instanceof ApiError && error.status === 404) return <OrgNotFound org={org} />;
  if (error instanceof ApiError && error.status === 403) return <OrgDenied org={org} />;
  return <OrgFailed org={org} error={error} />;
}
