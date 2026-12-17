import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, CircleAlert } from 'lucide-react';
import { useEffect } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  createDatabaseMutation,
  listDatabasesQueryKey,
  listGatewaysOptions,
  listProjectsQueryKey,
  testDatabaseMutation,
  updateDatabaseMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Database } from '@/api/gen/types.gen';
import { messageFor } from '@/lib/errors';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, useToast } from '@/ui';
import { dbError, type Kind, kindLabels, kinds, type TLS, tlsLabels, tlsModes } from './dbLabels';
import styles from './Sync.module.css';

const namePattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

function makeSchema(original?: Database) {
  return z
    .object({
      project: z.string(),
      name: z.string().trim(),
      kind: z.enum(['postgres', 'redis']),
      host: z.string().trim(),
      port: z.string().trim(),
      database: z.string().trim(),
      username: z.string().trim(),
      password: z.string(),
      tls: z.enum(['disable', 'require', 'verify-full']),
      roles: z.string(),
      acl: z.string().trim(),
      gateway: z.string(),
    })
    .superRefine((v, ctx) => {
      const issue = (path: string, code: string) =>
        ctx.addIssue({ code: 'custom', path: [path], message: messageFor(code) });
      if (!original) {
        if (!v.project) issue('project', 'required');
        if (!namePattern.test(v.name)) issue('name', 'invalid_database_name');
      }
      if (!v.host) issue('host', 'required');
      else if (/[\s/]/.test(v.host)) issue('host', 'invalid_setting');
      if (v.port && !/^\d{1,5}$/.test(v.port)) issue('port', 'invalid_setting');
      if (v.kind === 'postgres') {
        if (!v.database) issue('database', 'required');
        if (!v.username) issue('username', 'required');
      }
    });
}

type Values = z.input<ReturnType<typeof makeSchema>>;
type Name = keyof Values;

const LOCATIONS: Record<string, Name> = {
  'body.name': 'name',
  'body.host': 'host',
  'body.port': 'port',
  'body.database': 'database',
  'body.username': 'username',
  'body.password': 'password',
  'body.grant_acl': 'acl',
  'body.gateway': 'gateway',
};

function defaults(d?: Database, project?: string): Values {
  return {
    project: d?.project ?? project ?? '',
    name: d?.name ?? '',
    kind: d?.kind ?? 'postgres',
    host: d?.host ?? '',
    port: d ? String(d.port) : '',
    database: d?.database ?? '',
    username: d?.username ?? '',
    password: '',
    tls: d?.tls ?? 'disable',
    roles: d?.grant_roles.join(', ') ?? '',
    acl: d?.grant_acl ?? '',
    gateway: d?.gateway ?? '',
  };
}

function settingsOf(v: Values) {
  const pg = v.kind === 'postgres';
  return {
    host: v.host.trim(),
    port: v.port ? Number(v.port) : undefined,
    database: pg ? v.database.trim() : undefined,
    username: v.username.trim() || undefined,
    password: v.password || undefined,
    tls: v.tls as TLS,
    grant_roles: pg
      ? v.roles
          .split(/[,，\s]+/)
          .map((r) => r.trim())
          .filter(Boolean)
      : undefined,
    grant_acl: pg ? undefined : v.acl.trim() || undefined,
    gateway: v.gateway || undefined,
  };
}

/** 添加数据库连接 or 修改数据库连接, with 测试连接 before saving. */
export function DatabaseDialog({
  org,
  open,
  database,
  projects,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  /** The connection being changed; absent when adding one. */
  database?: Database;
  /** Projects the caller may add a connection to. */
  projects: string[];
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const form = useForm<Values>({
    resolver: zodResolver(makeSchema(database)),
    defaultValues: defaults(database, projects.length === 1 ? projects[0] : undefined),
  });
  const {
    register,
    control,
    setError,
    formState: { errors },
  } = form;
  const kind = useWatch({ control, name: 'kind' }) as Kind;
  const project = useWatch({ control, name: 'project' });

  // Gateways of the organization, for databases in private networks.
  const gateways = useQuery({ ...listGatewaysOptions({ path: { org } }), enabled: open });
  const gatewayList = gateways.data?.gateways ?? [];

  const test = useMutation(testDatabaseMutation());
  const create = useMutation(createDatabaseMutation());
  const update = useMutation(updateDatabaseMutation());
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, database);
  const version = loaded?.version;
  const save = database ? update : create;

  const { reset: resetTest } = test;
  useEffect(() => {
    const sub = form.watch(() => resetTest());
    return () => sub.unsubscribe();
  }, [form, resetTest]);

  useEffect(() => {
    if (open) form.reset(defaults(loaded, projects.length === 1 ? projects[0] : undefined));
  }, [open, loaded, projects, form]);

  const applyFieldErrors = (err: unknown): boolean => {
    if (!(err instanceof ApiError)) return false;
    let any = false;
    for (const f of err.fields) {
      const name = LOCATIONS[f.location] ?? (f.location.startsWith('body.grant_roles') ? 'roles' : undefined);
      if (!name) continue;
      setError(name, { message: messageFor(f.code) });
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
        path: { org, project: database?.project ?? v.project },
        body: { name: database?.name, kind: database?.kind ?? v.kind, ...settingsOf(v) },
      },
      { onError: (err) => void applyFieldErrors(err) },
    );
  });

  const onSave = form.handleSubmit((v) => {
    const done = (d: Database) => {
      void qc.invalidateQueries({ queryKey: listDatabasesQueryKey({ path: { org } }) });
      void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
      toast(database ? `已保存数据库连接 ${d.name}` : `已添加数据库连接 ${d.name}`);
      close();
    };
    const onError = (err: unknown) => void applyFieldErrors(err);
    if (database)
      update.mutate(
        {
          path: { org, project: database.project, name: database.name },
          body: { ...settingsOf(v), version },
        },
        { onSuccess: done, onError },
      );
    else
      create.mutate(
        { path: { org, project: v.project }, body: { name: v.name.trim(), kind: v.kind, ...settingsOf(v) } },
        { onSuccess: done, onError },
      );
  });

  const saveError =
    save.isError && !(save.error instanceof ApiError && save.error.fields.length > 0)
      ? dbError(save.error)
      : undefined;
  const testFailed =
    test.isError && !(test.error instanceof ApiError && test.error.fields.length > 0)
      ? dbError(test.error)
      : undefined;

  const text = (
    name: Name,
    label: string,
    opts: { hint?: string; placeholder?: string; secret?: boolean; mono?: boolean } = {},
  ) => (
    <Field label={label} hint={opts.hint} error={errors[name]?.message}>
      {({ id, describedBy, invalid }) => (
        <Input
          id={id}
          size="lg"
          mono={opts.mono ?? true}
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
      title={database ? '修改数据库连接' : '添加数据库连接'}
      meta={database && <span className={styles.mono}>{database.name}</span>}
      width={560}
      onSubmit={() => void onSave()}
      summary={
        <div className={styles.test}>
          <Button
            variant="secondary"
            size="lg"
            pending={test.isPending}
            disabled={!database && !project}
            onClick={() => void onTest()}
          >
            测试连接
          </Button>
          <span role="status">
            {test.isSuccess && (
              <span className={styles.ok}>
                <Check size={15} strokeWidth={2.4} aria-hidden />
                连接成功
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
            {database ? '保存' : '添加'}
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
      {database ? (
        <dl className={styles.fixed}>
          <dt>项目</dt>
          <dd className={styles.mono}>{database.project}</dd>
          <dt>类型</dt>
          <dd>{kindLabels[database.kind]}</dd>
        </dl>
      ) : (
        <>
          <fieldset className={styles.kinds}>
            <legend className={styles.kindLegend}>类型</legend>
            <div className={styles.kindOptions}>
              {kinds.map((k) => (
                <label key={k} className={styles.kind}>
                  <input type="radio" value={k} {...register('kind')} />
                  {kindLabels[k]}
                </label>
              ))}
            </div>
          </fieldset>
          <div className={styles.pair}>
            <Field label="项目" error={errors.project?.message}>
              {({ id, describedBy, invalid }) => (
                <select
                  id={id}
                  className={styles.select}
                  aria-describedby={describedBy}
                  aria-invalid={invalid || undefined}
                  {...register('project')}
                >
                  <option value="" disabled>
                    选择项目
                  </option>
                  {projects.map((p) => (
                    <option key={p} value={p}>
                      {p}
                    </option>
                  ))}
                </select>
              )}
            </Field>
            {text('name', '名称', { hint: '项目内唯一', placeholder: 'payment-db' })}
          </div>
        </>
      )}
      <div className={styles.pair}>
        {text('host', '主机', { placeholder: 'db.internal' })}
        {text('port', '端口', { placeholder: kind === 'redis' ? '6379' : '5432' })}
      </div>
      {kind === 'postgres' && text('database', '数据库名', { hint: '管理账号登录的数据库' })}
      <div className={styles.pair}>
        {text('username', '管理账号', {
          hint: kind === 'redis' ? '只设置了 requirepass 时留空' : '需要 CREATEROLE 权限',
        })}
        {text('password', '密码', {
          secret: true,
          hint: database ? '留空则保留已保存的密码' : undefined,
        })}
      </div>
      {(gatewayList.length > 0 || database?.gateway) && (
        <Field label="网络" hint="内网中的数据库经由内网网关连接" error={errors.gateway?.message}>
          {({ id, describedBy, invalid }) => (
            <select
              id={id}
              className={styles.select}
              aria-describedby={describedBy}
              aria-invalid={invalid || undefined}
              {...register('gateway')}
            >
              <option value="">直连</option>
              {gatewayList.map((g) => (
                <option key={g.name} value={g.name}>
                  {`经由 ${g.name}${g.online ? '' : '（离线）'}`}
                </option>
              ))}
            </select>
          )}
        </Field>
      )}
      <Field label="加密">
        {({ id, describedBy }) => (
          <select id={id} className={styles.select} aria-describedby={describedBy} {...register('tls')}>
            {tlsModes.map((m) => (
              <option key={m} value={m}>
                {tlsLabels[m]}
              </option>
            ))}
          </select>
        )}
      </Field>
      {kind === 'postgres'
        ? text('roles', '临时账号授予的角色', {
            hint: '已有的角色，用逗号分隔；留空则不能申请动态凭据',
            placeholder: 'app_readonly',
          })
        : text('acl', '临时账号的 ACL 规则', {
            hint: '留空则不能申请动态凭据',
            placeholder: '~cache:* +@read',
          })}
    </Dialog>
  );
}
