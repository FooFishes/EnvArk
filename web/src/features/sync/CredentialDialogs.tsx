import { useMutation, useQueryClient } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useEffect, useState } from 'react';
import {
  createCredentialMutation,
  listCredentialsQueryKey,
  listDatabasesQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Database, NewCredential } from '@/api/gen/types.gen';
import { Dots } from '@/features/project/bits';
import { tr } from '@/i18n';
import { dateTime } from '@/lib/format';
import {
  Button,
  CancelButton,
  CopyButton,
  copyText,
  Dialog,
  Field,
  layout,
  NativeSelect,
  ProductName,
  REVEAL_FOR,
  RevealButton,
} from '@/ui';
import { dbError, kindLabels } from './dbLabels';
import styles from './Sync.module.css';

/** A connection as one select value: project/name. */
const id = (d: Database) => `${d.project}/${d.name}`;

/** Requests a temporary account of a connection; the result shows in NewCredentialDialog. */
export function useRequestCredential(org: string, onCreated: (c: NewCredential) => void) {
  const qc = useQueryClient();
  return useMutation({
    ...createCredentialMutation(),
    onSuccess: (c) => {
      void qc.invalidateQueries({ queryKey: listCredentialsQueryKey({ path: { org } }) });
      void qc.invalidateQueries({ queryKey: listDatabasesQueryKey({ path: { org } }) });
      onCreated(c);
    },
  });
}

/** 申请动态凭据 from 动态凭据: choose one of the connections that hand out accounts. */
export function RequestDialog({
  org,
  open,
  databases,
  onOpenChange,
  onCreated,
}: {
  org: string;
  open: boolean;
  /** Connections the caller may request an account of. */
  databases: Database[];
  onOpenChange: (open: boolean) => void;
  onCreated: (c: NewCredential) => void;
}) {
  const [chosen, setChosen] = useState('');
  const request = useRequestCredential(org, (c) => {
    onOpenChange(false);
    onCreated(c);
  });
  const { reset } = request;
  useEffect(() => {
    if (!open) return;
    reset();
    setChosen(databases.length === 1 && databases[0] ? id(databases[0]) : '');
  }, [open, databases, reset]);
  const target = databases.find((d) => id(d) === chosen);

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('申请动态凭据')}
      width={480}
      onSubmit={() => target && request.mutate({ path: { org, project: target.project, name: target.name } })}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" disabled={!target} pending={request.isPending}>
            {tr('申请')}
          </Button>
        </>
      }
    >
      {request.isError && (
        <p role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {dbError(request.error)}
        </p>
      )}
      <Field label={tr('数据库连接||one')} hint={tr('临时账号 1 小时后自动删除')}>
        {({ id: fieldId, describedBy }) => (
          <NativeSelect
            id={fieldId}
            aria-describedby={describedBy}
            value={chosen}
            onChange={(e) => setChosen(e.target.value)}
          >
            <option value="" disabled>
              {tr('选择数据库连接')}
            </option>
            {databases.map((d) => (
              <option key={id(d)} value={id(d)}>
                {tr('{project} / {name}（{kind}）', {
                  project: d.project,
                  name: d.name,
                  kind: kindLabels[d.kind],
                })}
              </option>
            ))}
          </NativeSelect>
        )}
      </Field>
    </Dialog>
  );
}

function useCopy() {
  const [error, setError] = useState<string>();
  const copy = async (text: string) => {
    const ok = await copyText(text);
    setError(ok ? undefined : tr('无法写入剪贴板'));
    return ok;
  };
  return { copy, error };
}

/**
 * The temporary account right after it was created. The password is not
 * stored, so this is the only time it can be seen.
 */
export function NewCredentialDialog({
  credential: c,
  onClose,
}: {
  credential?: NewCredential;
  onClose: () => void;
}) {
  const { copy, error } = useCopy();
  const [shown, setShown] = useState(false);

  useEffect(() => {
    if (!shown) return;
    const timer = setTimeout(() => setShown(false), REVEAL_FOR);
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') setShown(false);
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [shown]);

  useEffect(() => {
    if (!c) setShown(false);
  }, [c]);

  const host = c && (c.host.includes(':') ? `[${c.host}]` : c.host);
  return (
    <Dialog
      open={c !== undefined}
      onOpenChange={(o) => !o && onClose()}
      title={tr('临时账号已创建')}
      meta={c && <span className={styles.mono}>{`${c.project} / ${c.database}`}</span>}
      width={560}
      actions={
        <Button variant="primary" size="lg" onClick={onClose}>
          {tr('关闭')}
        </Button>
      }
    >
      {c && (
        <>
          <div className={styles.credentials}>
            <div className={styles.credential}>
              <span className={styles.credentialLabel}>{tr('账号')}</span>
              <span className={styles.credentialValue}>{c.username}</span>
              <span className={styles.credentialActions}>
                <CopyButton size="sm" aria-label={tr('复制账号')} onCopy={() => copy(c.username)} />
              </span>
            </div>
            <div className={styles.credential}>
              <span className={styles.credentialLabel}>{tr('密码')}</span>
              {shown ? (
                <span className={styles.credentialValue}>{c.password}</span>
              ) : (
                <Dots className={styles.credentialValue} />
              )}
              <span className={styles.credentialActions}>
                <RevealButton
                  size="sm"
                  shown={shown}
                  aria-label={shown ? tr('隐藏密码') : tr('显示密码')}
                  onClick={() => setShown(!shown)}
                />
                <CopyButton size="sm" aria-label={tr('复制密码')} onCopy={() => copy(c.password)} />
              </span>
            </div>
            <p className={styles.once}>{tr('关闭后无法再次查看密码')}</p>
            {error && (
              <p role="alert" className={layout.errorText}>
                {error}
              </p>
            )}
          </div>
          <dl className={styles.fixed}>
            <dt>{tr('类型')}</dt>
            <dd>
              <ProductName product={c.database_kind}>{kindLabels[c.database_kind]}</ProductName>
            </dd>
            <dt>{tr('地址')}</dt>
            <dd className={styles.mono}>{`${host}:${c.port}`}</dd>
            {c.dbname && (
              <>
                <dt>{tr('数据库名')}</dt>
                <dd className={styles.mono}>{c.dbname}</dd>
              </>
            )}
            <dt>{tr('到期时间')}</dt>
            <dd>{dateTime(c.expires_at)}</dd>
          </dl>
        </>
      )}
    </Dialog>
  );
}
