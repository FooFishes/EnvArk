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
import { tr } from '@/i18n';
import { messageFor } from '@/lib/errors';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, NativeSelect, ProductName, useToast } from '@/ui';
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
      toast(
        database
          ? tr('已保存数据库连接 {name}', { name: d.name })
          : tr('已添加数据库连接 {name}', { name: d.name }),
      );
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
      title={database ? tr('修改数据库连接') : tr('添加数据库连接')}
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
            {database ? tr('保存') : tr('添加')}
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
          <dt>{tr('项目')}</dt>
          <dd className={styles.mono}>{database.project}</dd>
          <dt>{tr('类型')}</dt>
          <dd>
            <ProductName product={database.kind}>{kindLabels[database.kind]}</ProductName>
          </dd>
        </dl>
      ) : (
        <>
          <fieldset className={styles.kinds}>
            <legend className={styles.kindLegend}>{tr('类型')}</legend>
            <div className={styles.kindOptions}>
              {kinds.map((k) => (
                <label key={k} className={styles.kind}>
                  <input type="radio" value={k} {...register('kind')} />
                  <ProductName product={k}>{kindLabels[k]}</ProductName>
                </label>
              ))}
            </div>
          </fieldset>
          <div className={styles.pair}>
            <Field label={tr('项目')} error={errors.project?.message}>
              {({ id, describedBy, invalid }) => (
                <NativeSelect
                  id={id}
                  aria-describedby={describedBy}
                  aria-invalid={invalid || undefined}
                  {...register('project')}
                >
                  <option value="" disabled>
                    {tr('选择项目')}
                  </option>
                  {projects.map((p) => (
                    <option key={p} value={p}>
                      {p}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </Field>
            {text('name', tr('名称'), { hint: tr('项目内唯一'), placeholder: 'payment-db' })}
          </div>
        </>
      )}
      <div className={styles.pair}>
        {text('host', tr('主机'), { placeholder: 'db.internal' })}
        {text('port', tr('端口'), { placeholder: kind === 'redis' ? '6379' : '5432' })}
      </div>
      {kind === 'postgres' && text('database', tr('数据库名'), { hint: tr('管理账号登录的数据库') })}
      <div className={styles.pair}>
        {text('username', tr('管理账号'), {
          hint: kind === 'redis' ? tr('只设置了 requirepass 时留空') : tr('需要 CREATEROLE 权限'),
        })}
        {text('password', tr('密码'), {
          secret: true,
          hint: database ? tr('留空则保留已保存的密码') : undefined,
        })}
      </div>
      {(gatewayList.length > 0 || database?.gateway) && (
        <Field label={tr('网络')} hint={tr('内网中的数据库经由内网网关连接')} error={errors.gateway?.message}>
          {({ id, describedBy, invalid }) => (
            <NativeSelect
              id={id}
              aria-describedby={describedBy}
              aria-invalid={invalid || undefined}
              {...register('gateway')}
            >
              <option value="">{tr('直连')}</option>
              {gatewayList.map((g) => (
                <option key={g.name} value={g.name}>
                  {tr('经由 {name}{online}', { name: g.name, online: g.online ? '' : tr('（离线）') })}
                </option>
              ))}
            </NativeSelect>
          )}
        </Field>
      )}
      <Field label={tr('加密||mode')}>
        {({ id, describedBy }) => (
          <NativeSelect id={id} aria-describedby={describedBy} {...register('tls')}>
            {tlsModes.map((m) => (
              <option key={m} value={m}>
                {tlsLabels[m]}
              </option>
            ))}
          </NativeSelect>
        )}
      </Field>
      {kind === 'postgres'
        ? text('roles', tr('临时账号授予的角色'), {
            hint: tr('已有的角色，用逗号分隔；留空则不能申请动态凭据'),
            placeholder: 'app_readonly',
          })
        : text('acl', tr('临时账号的 ACL 规则'), {
            hint: tr('留空则不能申请动态凭据'),
            placeholder: '~cache:* +@read',
          })}
    </Dialog>
  );
}
