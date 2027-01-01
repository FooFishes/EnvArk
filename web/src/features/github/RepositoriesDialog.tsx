import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  disconnectGitHubRepositoryMutation,
  listGitHubRepositoriesOptions,
  listGitHubRepositoriesQueryKey,
  startGitHubAuthorizationMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, Dialog, layout, useToast } from '@/ui';
import { rememberOrg } from './flow';
import styles from './GitHub.module.css';

/** Sends the browser to GitHub to pick repositories for the organization. */
export function useConnectRepositories(org: string) {
  const start = useMutation({
    ...startGitHubAuthorizationMutation(),
    onSuccess: (r) => {
      rememberOrg(org);
      window.location.assign(r.url);
    },
  });
  return { connect: () => start.mutate({ path: { org } }), pending: start.isPending, error: start.error };
}

/** GitHub 仓库: what the organization connected through the GitHub App. */
export function RepositoriesDialog({
  org,
  open,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const path = { org };
  const { data } = useQuery({ ...listGitHubRepositoriesOptions({ path }), enabled: open });
  const { connect, pending, error } = useConnectRepositories(org);
  const disconnect = useMutation({
    ...disconnectGitHubRepositoryMutation(),
    onSuccess: () => {
      toast(tr('已断开仓库'));
      void qc.invalidateQueries({ queryKey: listGitHubRepositoriesQueryKey({ path }) });
    },
  });
  const repos = data?.repositories ?? [];
  const failed = error ?? disconnect.error;
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('GitHub 仓库')}
      width={520}
      dirty={false}
      actions={
        <>
          <Button variant="secondary" size="lg" onClick={() => onOpenChange(false)}>
            {tr('关闭')}
          </Button>
          <Button variant="primary" size="lg" pending={pending} onClick={connect}>
            {tr('连接仓库')}
          </Button>
        </>
      }
    >
      {failed && (
        <p role="alert" className={layout.errorText}>
          {errorMessage(failed)}
        </p>
      )}
      {repos.length === 0 ? (
        <p className={styles.intro}>{tr('还没有连接仓库。连接后，同步到这些仓库不需要访问令牌。')}</p>
      ) : (
        <ul className={styles.repos} aria-label={tr('GitHub 仓库')}>
          {repos.map((r) => (
            <li key={r.id} className={styles.repo}>
              <span className={styles.repoText}>
                <span className={styles.repoName}>{r.name}</span>
                <span className={styles.hint}>
                  {r.target_count > 0
                    ? tr('{count} 个同步目标', { count: r.target_count })
                    : tr('由 {name} 连接', { name: r.connected_by })}
                </span>
              </span>
              <Button
                size="sm"
                variant="dangerText"
                disabled={r.target_count > 0}
                pending={disconnect.isPending && disconnect.variables?.path.repository === r.id}
                aria-label={tr('断开 {name}', { name: r.name })}
                onClick={() => disconnect.mutate({ path: { org, repository: r.id } })}
              >
                {tr('断开')}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </Dialog>
  );
}
