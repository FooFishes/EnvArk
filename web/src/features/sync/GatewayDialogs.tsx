import { useMutation, useQueryClient } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useEffect, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  createGatewayMutation,
  listGatewaysQueryKey,
  reregisterGatewayMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { TokenOutputBody } from '@/api/gen/types.gen';
import { Dots } from '@/features/project/bits';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { dateTime } from '@/lib/format';
import {
  Button,
  CancelButton,
  ConfirmDialog,
  CopyButton,
  copyText,
  Dialog,
  Field,
  Input,
  layout,
  REVEAL_FOR,
  RevealButton,
} from '@/ui';
import styles from './Sync.module.css';

const namePattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

/** The command that registers and starts the gateway. */
function commandOf(t: TokenOutputBody, token: string): string {
  return gatewayCommand(t.server, token);
}

/** The same from a server address, empty for the one the console is open at. */
export function gatewayCommand(server: string | undefined, token: string): string {
  return `envarkd --gateway --server ${server || window.location.origin} --token ${token}`;
}

/** 添加内网网关: a name, then the one-time command. */
export function AddGatewayDialog({
  org,
  open,
  onOpenChange,
  onToken,
}: {
  org: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onToken: (t: TokenOutputBody) => void;
}) {
  const qc = useQueryClient();
  const [name, setName] = useState('');
  const [tried, setTried] = useState(false);
  const create = useMutation(createGatewayMutation());
  const { reset } = create;
  useEffect(() => {
    if (!open) return;
    reset();
    setName('');
    setTried(false);
  }, [open, reset]);

  const invalid = !namePattern.test(name.trim()) ? messageFor('invalid_gateway_name') : undefined;
  const fieldError = tried ? (invalid ?? fieldMessage(create.error, 'body.name')) : undefined;
  const failed =
    create.isError && !(create.error instanceof ApiError && create.error.fields.length > 0)
      ? errorMessage(create.error)
      : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('添加内网网关')}
      width={480}
      onSubmit={() => {
        setTried(true);
        if (invalid) return;
        create.mutate(
          { path: { org }, body: { name: name.trim() } },
          {
            onSuccess: (t) => {
              void qc.invalidateQueries({ queryKey: listGatewaysQueryKey({ path: { org } }) });
              onOpenChange(false);
              onToken(t);
            },
          },
        );
      }}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            {tr('生成注册命令')}
          </Button>
        </>
      }
    >
      {failed && (
        <p role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {failed}
        </p>
      )}
      <Field label={tr('名称')} hint={tr('组织内唯一，例如 office')} error={fieldError}>
        {({ id, describedBy, invalid: bad }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoComplete="off"
            aria-describedby={describedBy}
            invalid={bad}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        )}
      </Field>
    </Dialog>
  );
}

/** 重新注册: a confirmation, then the one-time command. */
export function ReregisterDialog({
  org,
  name,
  onClose,
  onToken,
}: {
  org: string;
  name?: string;
  onClose: () => void;
  onToken: (t: TokenOutputBody) => void;
}) {
  const again = useMutation(reregisterGatewayMutation());
  const { reset } = again;
  useEffect(() => {
    if (name) reset();
  }, [name, reset]);
  return (
    <ConfirmDialog
      open={name !== undefined}
      onOpenChange={(o) => !o && onClose()}
      title={name ? tr('重新注册内网网关 {name}？', { name }) : ''}
      description={tr(
        '用新命令注册后，原来的网关断开连接并且不能再连接。经由它的数据库连接改由新的网关连接。',
      )}
      confirmLabel={tr('生成注册命令')}
      pending={again.isPending}
      error={again.isError ? errorMessage(again.error) : undefined}
      onConfirm={() =>
        name &&
        again.mutate(
          { path: { org, name } },
          {
            onSuccess: (t) => {
              onClose();
              onToken(t);
            },
          },
        )
      }
    />
  );
}

/** The one-time command; the token is not stored, so this is the only time it can be seen. */
export function CommandDialog({ token: t, onClose }: { token?: TokenOutputBody; onClose: () => void }) {
  const [shown, setShown] = useState(false);
  const [error, setError] = useState<string>();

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
    if (!t) {
      setShown(false);
      setError(undefined);
    }
  }, [t]);

  const copy = async () => {
    if (!t) return false;
    const ok = await copyText(commandOf(t, t.token));
    setError(ok ? undefined : tr('无法写入剪贴板'));
    return ok;
  };

  return (
    <Dialog
      open={t !== undefined}
      onOpenChange={(o) => !o && onClose()}
      title={tr('在内网服务器上运行')}
      meta={t && <span className={styles.mono}>{t.name}</span>}
      width={640}
      actions={
        <Button variant="primary" size="lg" onClick={onClose}>
          {tr('完成')}
        </Button>
      }
    >
      {t && (
        <div className={styles.credentials}>
          <div className={styles.credential}>
            <span className={styles.credentialLabel}>{tr('命令')}</span>
            <span className={styles.credentialValue}>
              {commandOf(t, '')}
              {shown ? t.token : <Dots />}
            </span>
            <span className={styles.credentialActions}>
              <RevealButton
                size="sm"
                shown={shown}
                aria-label={shown ? tr('隐藏令牌') : tr('显示令牌')}
                onClick={() => setShown(!shown)}
              />
              <CopyButton size="sm" aria-label={tr('复制命令')} onCopy={copy} />
            </span>
          </div>
          <p className={styles.once}>
            {tr('令牌只能使用一次，{expiresAt} 前有效。关闭后无法再次查看。', {
              expiresAt: dateTime(t.expires_at),
            })}
          </p>
          {error && (
            <p role="alert" className={layout.errorText}>
              {error}
            </p>
          )}
        </div>
      )}
    </Dialog>
  );
}
