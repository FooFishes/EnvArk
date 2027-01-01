import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { ArrowUpRight } from 'lucide-react';
import { useState } from 'react';
import {
  deleteGitHubAppMutation,
  getGitHubAppOptions,
  getGitHubAppQueryKey,
  startGitHubAppRegistrationMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { GitHubApp } from '@/api/gen/types.gen';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { dateTime } from '@/lib/format';
import { Button, ConfirmDialog, Field, Input, layout, ProductName, useToast } from '@/ui';
import { postManifest, rememberOrg } from './flow';
import styles from './GitHub.module.css';

const accountPattern = /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$/;

/** 实例设置 / GitHub 授权: the GitHub App that sync targets may push with. */
export function GitHubAppPage({ org }: { org: string }) {
  const { data } = useSuspenseQuery(getGitHubAppOptions());
  return (
    <InstanceFrame org={org} current="github">
      <div className={styles.page}>
        <p className={styles.intro}>
          {tr('创建一个属于此实例的 GitHub App 后，同步到 GitHub Actions 时可以选仓库授权，不用填写访问令牌')}
        </p>
        {data.app ? (
          <Connected app={data.app} />
        ) : (
          <Create org={org} missing={data.missing === 'public_url'} />
        )}
      </div>
    </InstanceFrame>
  );
}

function Create({ org, missing }: { org: string; missing: boolean }) {
  const [owner, setOwner] = useState<'user' | 'org'>('user');
  const [account, setAccount] = useState('');
  const [open, setOpen] = useState(false);
  const [invalid, setInvalid] = useState(false);
  const start = useMutation({
    ...startGitHubAppRegistrationMutation(),
    onSuccess: (r) => {
      rememberOrg(org);
      postManifest(r.url, r.manifest);
    },
  });

  const submit = () => {
    const name = account.trim();
    if (owner === 'org' && !accountPattern.test(name)) return setInvalid(true);
    start.mutate({ body: { organization: owner === 'org' ? name : undefined, public: open } });
  };

  return (
    <>
      {missing && (
        <p role="status" className={styles.hint}>
          {tr('需要先在服务端设置公开地址 ENVARK_PUBLIC_URL')}
        </p>
      )}
      {start.isError && (
        <p role="alert" className={layout.errorText}>
          {errorMessage(start.error)}
        </p>
      )}
      <fieldset className={styles.group}>
        <legend>{tr('App 归属')}</legend>
        <div className={styles.options}>
          <label className={styles.option}>
            <input type="radio" name="owner" checked={owner === 'user'} onChange={() => setOwner('user')} />
            {tr('个人账号')}
          </label>
          <label className={styles.option}>
            <input type="radio" name="owner" checked={owner === 'org'} onChange={() => setOwner('org')} />
            {tr('GitHub 组织')}
          </label>
        </div>
      </fieldset>
      {owner === 'org' && (
        <div className={styles.field}>
          <Field
            label={tr('GitHub 组织名')}
            hint={tr('需要是该组织的所有者')}
            error={invalid ? messageFor('invalid_github_account') : undefined}
          >
            {({ id, describedBy, invalid: bad }) => (
              <Input
                id={id}
                size="lg"
                mono
                autoComplete="off"
                placeholder="acme"
                value={account}
                invalid={bad}
                aria-describedby={describedBy}
                onChange={(e) => {
                  setAccount(e.target.value);
                  setInvalid(false);
                }}
              />
            )}
          </Field>
        </div>
      )}
      <fieldset className={styles.group}>
        <legend>{tr('安装范围')}</legend>
        <div className={styles.options}>
          <label className={styles.option}>
            <input type="radio" name="public" checked={!open} onChange={() => setOpen(false)} />
            {tr('仅归属账号')}
          </label>
          <label className={styles.option}>
            <input type="radio" name="public" checked={open} onChange={() => setOpen(true)} />
            {tr('任何 GitHub 账号')}
          </label>
        </div>
        <p className={styles.hint}>
          {open
            ? tr('可以同步到其他账号或组织的仓库；别人安装此 App 也无法读取 EnvArk 中的内容')
            : tr('只能同步到归属账号自己的仓库')}
        </p>
      </fieldset>
      <Button variant="primary" size="lg" disabled={missing} pending={start.isPending} onClick={submit}>
        {tr('前往 GitHub 创建')}
      </Button>
      <p className={styles.hint}>
        {tr('App 只申请写入仓库与部署环境 Secrets 的权限，私钥自动传回并加密保存')}
      </p>
    </>
  );
}

function Connected({ app }: { app: GitHubApp }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { guard, dialog } = useReauth();
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<unknown>();
  const remove = useMutation(deleteGitHubAppMutation());

  const confirm = async () => {
    setError(undefined);
    try {
      const done = await guard(tr('移除 GitHub App'), async () => {
        await remove.mutateAsync({});
        toast(tr('已移除 GitHub App'));
        await qc.invalidateQueries({ queryKey: getGitHubAppQueryKey() });
      });
      if (!done) setRemoving(false);
    } catch (err) {
      setError(err);
    }
  };

  return (
    <>
      <dl className={styles.props}>
        <dt>GitHub App</dt>
        <dd>
          <a className={styles.link} href={app.url} target="_blank" rel="noreferrer">
            <ProductName product="github">{app.name}</ProductName>
            <ArrowUpRight size={14} strokeWidth={2} aria-hidden />
          </a>
        </dd>
        <dt>{tr('归属账号')}</dt>
        <dd>{app.owner}</dd>
        <dt>{tr('安装范围')}</dt>
        <dd>{app.public ? tr('任何 GitHub 账号') : tr('仅归属账号')}</dd>
        <dt>{tr('使用中')}</dt>
        <dd>{tr('{count} 个同步目标', { count: app.target_count })}</dd>
        <dt>{tr('创建||when')}</dt>
        <dd className={styles.created}>
          <span>{app.created_by}</span>
          <span>{dateTime(app.created_at)}</span>
        </dd>
      </dl>
      <Button
        variant="dangerText"
        disabled={app.target_count > 0}
        onClick={() => {
          setError(undefined);
          setRemoving(true);
        }}
      >
        {tr('移除 GitHub App')}
      </Button>
      {app.target_count > 0 && (
        <p className={styles.hint}>{tr('先删除使用它的同步目标，或把它们改为访问令牌')}</p>
      )}
      <ConfirmDialog
        open={removing}
        onOpenChange={setRemoving}
        title={tr('移除 GitHub App {name}？', { name: app.name })}
        description={tr(
          'EnvArk 删除保存的私钥，并断开所有组织已连接的仓库。App 仍留在 GitHub 上，需要由归属账号在 GitHub 删除。',
        )}
        confirmLabel={tr('移除')}
        danger
        pending={remove.isPending}
        error={error === undefined ? undefined : errorMessage(error)}
        onConfirm={() => void confirm()}
      />
      {dialog}
    </>
  );
}
