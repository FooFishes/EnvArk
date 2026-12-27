import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, CircleAlert } from 'lucide-react';
import { useEffect } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  createSyncTargetMutation,
  getEnvironmentOptions,
  listProjectsOptions,
  listSyncTargetsQueryKey,
  testSyncTargetMutation,
  updateSyncTargetMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { SyncSettings, SyncTarget } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, NativeSelect, ProductName, useToast } from '@/ui';
import { type Provider, providerLabels, providers, scopeLabel } from './labels';
import styles from './Sync.module.css';

const namePattern = /^[A-Za-z0-9._-]{1,64}$/;
const repoPattern = /^[A-Za-z0-9-]{1,39}\/[A-Za-z0-9._-]{1,100}$/;
const accountPattern = /^[0-9a-fA-F]{32}$/;
const scriptPattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

function isURL(raw: string) {
  try {
    const u = new URL(raw);
    return (u.protocol === 'http:' || u.protocol === 'https:') && u.host !== '';
  } catch {
    return false;
  }
}

/** The form; which fields apply depends on the platform. */
function makeSchema(original?: SyncTarget) {
  return z
    .object({
      provider: z.enum(['github', 'jenkins', 'cloudflare']),
      name: z.string().trim().regex(namePattern, messageFor('invalid_target_name')),
      project: z.string(),
      environment: z.string(),
      folder: z.string(),
      repository: z.string().trim(),
      githubEnvironment: z.string().trim(),
      apiUrl: z.string().trim(),
      url: z.string().trim(),
      jenkinsFolder: z.string().trim(),
      user: z.string().trim(),
      accountId: z.string().trim(),
      script: z.string().trim(),
      token: z.string().trim(),
    })
    .superRefine((v, ctx) => {
      const issue = (path: string, code: string) =>
        ctx.addIssue({ code: 'custom', path: [path], message: messageFor(code) });
      const keep = original !== undefined;
      if (!keep) {
        if (!v.project) issue('project', 'required');
        if (!v.environment) issue('environment', 'required');
      }
      switch (v.provider) {
        case 'github':
          if (!repoPattern.test(v.repository)) issue('repository', 'invalid_repository');
          if (v.apiUrl && !isURL(v.apiUrl)) issue('apiUrl', 'invalid_endpoint');
          break;
        case 'jenkins':
          if (!isURL(v.url)) issue('url', 'invalid_endpoint');
          // The credential is user:token; both are given together.
          if (!keep || v.user || v.token) {
            if (!v.user) issue('user', 'required');
            if (!v.token) issue('token', 'required');
          }
          break;
        case 'cloudflare':
          if (!accountPattern.test(v.accountId)) issue('accountId', 'invalid_account_id');
          if (!scriptPattern.test(v.script)) issue('script', 'invalid_script');
          break;
      }
      if (!keep && v.provider !== 'jenkins' && !v.token) issue('token', 'required');
    });
}

type Values = z.input<ReturnType<typeof makeSchema>>;
type Name = keyof Values;

/** Where the server reports each field. */
const LOCATIONS: Record<string, Name> = {
  'body.name': 'name',
  'body.project': 'project',
  'body.environment': 'environment',
  'body.folder': 'folder',
  'body.credential': 'token',
  'body.settings.github.repository': 'repository',
  'body.settings.github.environment': 'githubEnvironment',
  'body.settings.github.api_url': 'apiUrl',
  'body.settings.jenkins.url': 'url',
  'body.settings.jenkins.folder': 'jenkinsFolder',
  'body.settings.cloudflare.account_id': 'accountId',
  'body.settings.cloudflare.script': 'script',
};

/** Field codes of the server that mean something more specific for one field. */
const FIELD_CODES: Partial<Record<Name, string>> = {
  repository: 'invalid_repository',
  apiUrl: 'invalid_endpoint',
  url: 'invalid_endpoint',
  accountId: 'invalid_account_id',
  script: 'invalid_script',
  jenkinsFolder: 'invalid_setting',
  githubEnvironment: 'invalid_setting',
};

function defaults(t?: SyncTarget): Values {
  const s = t?.settings;
  return {
    provider: t?.provider ?? 'github',
    name: t?.name ?? '',
    project: t?.project ?? '',
    environment: t?.environment ?? '',
    folder: t?.folder ?? '/',
    repository: s?.github?.repository ?? '',
    githubEnvironment: s?.github?.environment ?? '',
    apiUrl: s?.github?.api_url ?? '',
    url: s?.jenkins?.url ?? '',
    jenkinsFolder: s?.jenkins?.folder ?? '',
    user: '',
    accountId: s?.cloudflare?.account_id ?? '',
    script: s?.cloudflare?.script ?? '',
    token: '',
  };
}

function settingsOf(v: Values): SyncSettings {
  switch (v.provider) {
    case 'github':
      return {
        github: {
          repository: v.repository.trim(),
          environment: v.githubEnvironment.trim() || undefined,
          api_url: v.apiUrl.trim() || undefined,
        },
      };
    case 'jenkins':
      return { jenkins: { url: v.url.trim(), folder: v.jenkinsFolder.trim() || undefined } };
    case 'cloudflare':
      return { cloudflare: { account_id: v.accountId.trim(), script: v.script.trim() } };
  }
}

function credentialOf(v: Values): string {
  if (v.provider === 'jenkins') return v.user && v.token ? `${v.user.trim()}:${v.token.trim()}` : '';
  return v.token.trim();
}

const tokenLabels: Record<Provider, string> = {
  github: tr('访问令牌'),
  jenkins: tr('API 令牌'),
  cloudflare: tr('API 令牌'),
};

const tokenHints: Record<Provider, string> = {
  github: tr('需要该仓库 Secrets 的读写权限'),
  jenkins: tr('需要管理凭据的权限'),
  cloudflare: tr('需要「Workers Scripts: Edit」权限'),
};

/** 添加同步目标 or 修改同步目标, with 测试连接 before saving. */
export function TargetDialog({
  org,
  open,
  target,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  /** The target being changed; absent when adding one. */
  target?: SyncTarget;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const form = useForm<Values>({
    resolver: zodResolver(makeSchema(target)),
    defaultValues: defaults(target),
  });
  const {
    register,
    control,
    setError,
    setValue,
    formState: { errors },
  } = form;
  const provider = useWatch({ control, name: 'provider' });
  const project = useWatch({ control, name: 'project' });
  const environment = useWatch({ control, name: 'environment' });

  const projects = useQuery({ ...listProjectsOptions({ path: { org } }), enabled: open && !target });
  const envs = projects.data?.projects.find((p) => p.name === project)?.environments ?? [];
  const env = useQuery({
    ...getEnvironmentOptions({ path: { org, project, env: environment } }),
    enabled: open && !target && project !== '' && environment !== '',
  });
  const folders = env.data?.folders.map((f) => f.path) ?? ['/'];

  const test = useMutation(testSyncTargetMutation());
  const create = useMutation(createSyncTargetMutation());
  const update = useMutation(updateSyncTargetMutation());
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, target);
  const version = loaded?.version;
  const save = target ? update : create;

  // A result belongs to the values it was tested with.
  const { reset: resetTest } = test;
  useEffect(() => {
    const sub = form.watch(() => resetTest());
    return () => sub.unsubscribe();
  }, [form, resetTest]);

  useEffect(() => {
    if (open) form.reset(defaults(loaded));
  }, [open, loaded, form]);

  /** Puts field errors of a failed request under their fields; true when there were any. */
  const applyFieldErrors = (err: unknown): boolean => {
    if (!(err instanceof ApiError)) return false;
    let any = false;
    for (const f of err.fields) {
      const name = LOCATIONS[f.location];
      if (!name) continue;
      const code = f.code === 'invalid_setting' ? (FIELD_CODES[name] ?? f.code) : f.code;
      setError(name, { message: messageFor(code) });
      any = true;
    }
    return any;
  };

  const close = () => {
    onOpenChange(false);
    test.reset();
    create.reset();
    update.reset();
  };

  const onTest = form.handleSubmit((v) => {
    test.mutate(
      {
        path: { org },
        body: { id: target?.id, provider: v.provider, settings: settingsOf(v), credential: credentialOf(v) },
      },
      { onError: (err) => void applyFieldErrors(err) },
    );
  });

  const onSave = form.handleSubmit((v) => {
    const done = (t: SyncTarget) => {
      void qc.invalidateQueries({ queryKey: listSyncTargetsQueryKey({ path: { org } }) });
      toast(
        target
          ? tr('已保存同步目标 {name}', { name: t.name })
          : tr('已添加同步目标 {name}', { name: t.name }),
      );
      close();
    };
    const onError = (err: unknown) => void applyFieldErrors(err);
    const settings = settingsOf(v);
    const credential = credentialOf(v);
    if (target)
      update.mutate(
        {
          path: { org, id: target.id },
          body: { name: v.name.trim(), settings, credential: credential || undefined, version },
        },
        { onSuccess: done, onError },
      );
    else
      create.mutate(
        {
          path: { org },
          body: {
            name: v.name.trim(),
            provider: v.provider,
            project: v.project,
            environment: v.environment,
            folder: v.folder === '/' ? undefined : v.folder,
            settings,
            credential,
          },
        },
        { onSuccess: done, onError },
      );
  });

  const saveError =
    save.isError && !(save.error instanceof ApiError && save.error.fields.length > 0)
      ? errorMessage(save.error)
      : undefined;
  const testFailed =
    test.isError && !(test.error instanceof ApiError && test.error.fields.length > 0)
      ? errorMessage(test.error)
      : undefined;
  const keepHint = target ? tr('留空则保留已保存的凭据') : tokenHints[provider];

  const text = (
    name: Name,
    label: string,
    opts: { hint?: string; placeholder?: string; secret?: boolean } = {},
  ) => (
    <Field label={label} hint={opts.hint} error={errors[name]?.message}>
      {({ id, describedBy, invalid }) => (
        <Input
          id={id}
          size="lg"
          mono
          type={opts.secret ? 'password' : undefined}
          autoComplete={opts.secret ? 'new-password' : 'off'}
          placeholder={opts.placeholder}
          aria-describedby={describedBy}
          invalid={invalid}
          {...register(name)}
        />
      )}
    </Field>
  );

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={target ? tr('修改同步目标') : tr('添加同步目标')}
      width={560}
      onSubmit={() => void onSave()}
      summary={
        <div className={styles.test}>
          <Button variant="secondary" size="lg" pending={test.isPending} onClick={() => void onTest()}>
            {tr('测试连接')}
          </Button>
          <span role="status">
            {test.isSuccess && (
              <span className={styles.ok}>
                <Check size={15} strokeWidth={2.4} aria-hidden />
                {tr('连接成功')}
              </span>
            )}
            {testFailed && (
              <span className={styles.fail}>
                <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
                {testFailed}
              </span>
            )}
          </span>
        </div>
      }
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={save.isPending}>
            {target ? tr('保存') : tr('添加')}
          </Button>
        </>
      }
    >
      {saveError && (
        <p role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {saveError}
        </p>
      )}
      {target ? (
        <dl className={styles.fixed}>
          <dt>{tr('平台')}</dt>
          <dd>
            <ProductName product={target.provider}>{providerLabels[target.provider]}</ProductName>
          </dd>
          <dt>{tr('绑定范围')}</dt>
          <dd className={styles.mono}>{scopeLabel(target)}</dd>
        </dl>
      ) : (
        <>
          <fieldset className={styles.kinds}>
            <legend className={styles.kindLegend}>{tr('平台')}</legend>
            <div className={styles.kindOptions}>
              {providers.map((p) => (
                <label key={p} className={styles.kind}>
                  <input type="radio" value={p} {...register('provider')} />
                  <ProductName product={p}>{providerLabels[p]}</ProductName>
                </label>
              ))}
            </div>
          </fieldset>
          <div className={styles.triple}>
            <Field label={tr('项目')} error={errors.project?.message}>
              {({ id, describedBy, invalid }) => (
                <NativeSelect
                  id={id}
                  aria-describedby={describedBy}
                  aria-invalid={invalid || undefined}
                  {...register('project', {
                    onChange: () => {
                      setValue('environment', '');
                      setValue('folder', '/');
                    },
                  })}
                >
                  <option value="" disabled>
                    {tr('选择项目')}
                  </option>
                  {(projects.data?.projects ?? []).map((p) => (
                    <option key={p.id} value={p.name}>
                      {p.name}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </Field>
            <Field label={tr('环境')} error={errors.environment?.message}>
              {({ id, describedBy, invalid }) => (
                <NativeSelect
                  id={id}
                  disabled={!project}
                  aria-describedby={describedBy}
                  aria-invalid={invalid || undefined}
                  {...register('environment', { onChange: () => setValue('folder', '/') })}
                >
                  <option value="" disabled>
                    {tr('选择环境')}
                  </option>
                  {envs.map((e) => (
                    <option key={e.name} value={e.name}>
                      {e.name}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </Field>
            <Field label={tr('文件夹||one')} hint={tr('包括子文件夹')} error={errors.folder?.message}>
              {({ id, describedBy, invalid }) => (
                <NativeSelect
                  id={id}
                  disabled={!environment}
                  aria-describedby={describedBy}
                  aria-invalid={invalid || undefined}
                  {...register('folder')}
                >
                  {folders.map((f) => (
                    <option key={f} value={f}>
                      {f === '/' ? tr('整个环境') : f}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </Field>
          </div>
        </>
      )}
      {text('name', tr('名称'), { hint: messageFor('invalid_target_name') })}
      {provider === 'github' && (
        <>
          {text('repository', tr('仓库'), { placeholder: 'acme/payment-api' })}
          <div className={styles.pair}>
            {text('githubEnvironment', tr('部署环境'), { hint: tr('留空则写入仓库的 Secrets') })}
            {text('apiUrl', tr('API 地址'), {
              hint: tr('仅 GitHub Enterprise Server'),
              placeholder: 'https://api.github.com',
            })}
          </div>
          {text('token', tokenLabels.github, { hint: keepHint, secret: true })}
        </>
      )}
      {provider === 'jenkins' && (
        <>
          <div className={styles.pair}>
            {text('url', tr('地址'), { placeholder: 'https://ci.example.com' })}
            {text('jenkinsFolder', tr('文件夹||one'), {
              hint: tr('留空则写入全局凭据'),
              placeholder: 'team/app',
            })}
          </div>
          <div className={styles.pair}>
            {text('user', tr('用户名'), { hint: target ? tr('更换凭据时填写') : undefined })}
            {text('token', tokenLabels.jenkins, { hint: keepHint, secret: true })}
          </div>
        </>
      )}
      {provider === 'cloudflare' && (
        <>
          <div className={styles.pair}>
            {text('accountId', tr('账户 ID'), { hint: tr('32 位十六进制') })}
            {text('script', tr('Worker 名称'), { placeholder: 'edge-gateway' })}
          </div>
          {text('token', tokenLabels.cloudflare, { hint: keepHint, secret: true })}
        </>
      )}
    </Dialog>
  );
}
