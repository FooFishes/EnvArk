import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useEffect, useState } from 'react';
import {
  createRotationMutation,
  getEnvironmentOptions,
  listDatabasesQueryKey,
  listProjectsOptions,
  listRotationsQueryKey,
  updateRotationMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Database, Rotation } from '@/api/gen/types.gen';
import { messageFor } from '@/lib/errors';
import { keyPath } from '@/lib/format';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, useToast } from '@/ui';
import { dbError, kindLabels } from './dbLabels';
import styles from './Sync.module.css';

/** A connection as one select value: project/name. */
const id = (d: Database) => `${d.project}/${d.name}`;

/** The default and the bounds of a rotation period, in days. */
export const PERIOD = { initial: 30, min: 1, max: 365 };

function periodError(raw: string): string | undefined {
  const n = Number(raw);
  if (!/^\d+$/.test(raw.trim()) || n < PERIOD.min || n > PERIOD.max)
    return `${PERIOD.min} 至 ${PERIOD.max} 天`;
  return undefined;
}

function useRefresh(org: string) {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: listRotationsQueryKey({ path: { org } }) });
    void qc.invalidateQueries({ queryKey: listDatabasesQueryKey({ path: { org } }) });
  };
}

/**
 * 开启自动轮换: a connection, the account whose password changes, and the key
 * that holds it. The first rotation runs at once, so a wrong account or a
 * connection that cannot change passwords fails here.
 */
export function RotationDialog({
  org,
  open,
  databases,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  /** Connections the caller manages. */
  databases: Database[];
  onOpenChange: (open: boolean) => void;
}) {
  const toast = useToast();
  const refresh = useRefresh(org);
  const [conn, setConn] = useState('');
  const [username, setUsername] = useState('');
  const [env, setEnv] = useState('');
  const [secret, setSecret] = useState('');
  const [period, setPeriod] = useState(String(PERIOD.initial));
  const [tried, setTried] = useState(false);
  const create = useMutation(createRotationMutation());
  const { reset } = create;

  useEffect(() => {
    if (!open) return;
    reset();
    setConn(databases.length === 1 && databases[0] ? id(databases[0]) : '');
    setUsername('');
    setEnv('');
    setSecret('');
    setPeriod(String(PERIOD.initial));
    setTried(false);
  }, [open, databases, reset]);

  const database = databases.find((d) => id(d) === conn);
  const project = database?.project ?? '';
  const projects = useQuery({ ...listProjectsOptions({ path: { org } }), enabled: open });
  const envs = projects.data?.projects.find((p) => p.name === project)?.environments ?? [];
  const detail = useQuery({
    ...getEnvironmentOptions({ path: { org, project, env } }),
    enabled: open && project !== '' && env !== '',
  });
  // Keys that can take a rotation: single-line text of its own, writable, not rotated yet.
  const keys = (detail.data?.secrets ?? []).filter(
    (s) => s.value_type === 'text' && !s.ref && !s.rotated && s.can.write,
  );
  const chosen = keys.find((s) => s.id === secret);

  const errors = {
    conn: !database ? messageFor('required') : undefined,
    username: !username.trim() ? messageFor('required') : undefined,
    env: !env ? messageFor('required') : undefined,
    secret: !chosen ? messageFor('required') : undefined,
    period: periodError(period),
  };
  const shown = (e: string | undefined) => (tried ? e : undefined);

  const submit = () => {
    setTried(true);
    if (Object.values(errors).some(Boolean) || !database || !chosen) return;
    create.mutate(
      {
        path: { org, project: database.project, name: database.name },
        body: {
          username: username.trim(),
          environment: env,
          folder: chosen.folder === '/' ? undefined : chosen.folder,
          key: chosen.key,
          period_days: Number(period),
        },
      },
      {
        onSuccess: (r) => {
          refresh();
          toast(`已开启自动轮换 ${r.key}`);
          onOpenChange(false);
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title="开启自动轮换"
      width={560}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            开启
          </Button>
        </>
      }
    >
      {create.isError && (
        <p role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {dbError(create.error)}
        </p>
      )}
      <div className={styles.pair}>
        <Field label="数据库连接" error={shown(errors.conn)}>
          {({ id: fieldId, describedBy, invalid }) => (
            <select
              id={fieldId}
              className={styles.select}
              aria-describedby={describedBy}
              aria-invalid={invalid || undefined}
              value={conn}
              onChange={(e) => {
                setConn(e.target.value);
                setEnv('');
                setSecret('');
              }}
            >
              <option value="" disabled>
                选择数据库连接
              </option>
              {databases.map((d) => (
                <option key={id(d)} value={id(d)}>
                  {d.project} / {d.name}（{kindLabels[d.kind]}）
                </option>
              ))}
            </select>
          )}
        </Field>
        <Field label="账号" hint="密码被轮换的数据库账号" error={shown(errors.username)}>
          {({ id: fieldId, describedBy, invalid }) => (
            <Input
              id={fieldId}
              size="lg"
              mono
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          )}
        </Field>
      </div>
      <div className={styles.pair}>
        <Field label="环境" error={shown(errors.env)}>
          {({ id: fieldId, describedBy, invalid }) => (
            <select
              id={fieldId}
              className={styles.select}
              disabled={!project}
              aria-describedby={describedBy}
              aria-invalid={invalid || undefined}
              value={env}
              onChange={(e) => {
                setEnv(e.target.value);
                setSecret('');
              }}
            >
              <option value="" disabled>
                选择环境
              </option>
              {envs.map((e) => (
                <option key={e.name} value={e.name}>
                  {e.name}
                </option>
              ))}
            </select>
          )}
        </Field>
        <Field label="密钥" hint="单行文本，新密码写入这里" error={shown(errors.secret)}>
          {({ id: fieldId, describedBy, invalid }) => (
            <select
              id={fieldId}
              className={styles.select}
              disabled={!env}
              aria-describedby={describedBy}
              aria-invalid={invalid || undefined}
              value={secret}
              onChange={(e) => setSecret(e.target.value)}
            >
              <option value="" disabled>
                {env && detail.isSuccess && keys.length === 0 ? '没有可用的密钥' : '选择密钥'}
              </option>
              {keys.map((s) => (
                <option key={s.id} value={s.id}>
                  {keyPath(s.folder, s.key)}
                </option>
              ))}
            </select>
          )}
        </Field>
      </div>
      <PeriodField value={period} onChange={setPeriod} error={shown(errors.period)} />
    </Dialog>
  );
}

function PeriodField({
  value,
  onChange,
  error,
}: {
  value: string;
  onChange: (v: string) => void;
  error?: string;
}) {
  return (
    <Field label="轮换周期（天）" hint={error ? undefined : '开启时立即轮换一次'} error={error}>
      {({ id, describedBy, invalid }) => (
        <Input
          id={id}
          size="lg"
          inputMode="numeric"
          aria-describedby={describedBy}
          invalid={invalid}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </Field>
  );
}

/** 修改周期 of one rotation; the next rotation moves with it. */
export function PeriodDialog({
  org,
  rotation: r,
  onClose,
}: {
  org: string;
  rotation?: Rotation;
  onClose: () => void;
}) {
  const toast = useToast();
  const refresh = useRefresh(org);
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(r !== undefined, r);
  const version = loaded?.version;
  const [period, setPeriod] = useState('');
  const update = useMutation(updateRotationMutation());
  const { reset } = update;
  useEffect(() => {
    if (!loaded) return;
    reset();
    setPeriod(String(loaded.period_days));
  }, [loaded, reset]);
  const error = periodError(period);

  return (
    <Dialog
      open={r !== undefined}
      onOpenChange={(o) => !o && onClose()}
      title="修改轮换周期"
      meta={r && <span className={styles.mono}>{r.key}</span>}
      width={420}
      onSubmit={() =>
        r &&
        !error &&
        update.mutate(
          { path: { org, id: r.id }, body: { period_days: Number(period), version } },
          {
            onSuccess: () => {
              refresh();
              toast(`已修改 ${r.key} 的轮换周期`);
              onClose();
            },
          },
        )
      }
      actions={
        <>
          <CancelButton onClick={onClose} />
          <Button type="submit" variant="primary" size="lg" disabled={!!error} pending={update.isPending}>
            保存
          </Button>
        </>
      }
    >
      {update.isError && (
        <p role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {dbError(update.error)}
        </p>
      )}
      <Field label="轮换周期（天）" hint="从最近一次轮换算起" error={period && error ? error : undefined}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            inputMode="numeric"
            aria-describedby={describedBy}
            invalid={invalid}
            value={period}
            onChange={(e) => setPeriod(e.target.value)}
          />
        )}
      </Field>
    </Dialog>
  );
}
