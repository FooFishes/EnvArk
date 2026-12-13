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
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { dateTime } from '@/lib/format';
import { Button, CancelButton, ConfirmDialog, Dialog, Field, Input, layout, useToast } from '@/ui';
import styles from './Sync.module.css';

/** A shown command goes back to dots after this long, and when the tab is hidden. */
const SHOW_FOR = 30_000;
const namePattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

/** The command that registers and starts the gateway. */
function commandOf(t: TokenOutputBody, token: string): string {
  const server = t.server || window.location.origin;
  return `envarkd --gateway --server ${server} --token ${token}`;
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
      title="添加内网网关"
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
            生成注册命令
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
      <Field label="名称" hint="组织内唯一，例如 office" error={fieldError}>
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
      title={name ? `重新注册内网网关 ${name}？` : ''}
      description="用新命令注册后，原来的网关断开连接并且不能再连接。经由它的数据库连接改由新的网关连接。"
      confirmLabel="生成注册命令"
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
  const toast = useToast();
  const [shown, setShown] = useState(false);
  const [error, setError] = useState<string>();

  useEffect(() => {
    if (!shown) return;
    const timer = setTimeout(() => setShown(false), SHOW_FOR);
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
    if (!t) return;
    setError(undefined);
    try {
      await navigator.clipboard.writeText(commandOf(t, t.token));
      toast('已复制');
    } catch {
      setError('无法写入剪贴板');
    }
  };

  return (
    <Dialog
      open={t !== undefined}
      onOpenChange={(o) => !o && onClose()}
      title="在内网服务器上运行"
      meta={t && <span className={styles.mono}>{t.name}</span>}
      width={640}
      actions={
        <Button variant="primary" size="lg" onClick={onClose}>
          完成
        </Button>
      }
    >
      {t && (
        <div className={styles.credentials}>
          <div className={styles.credential}>
            <span className={styles.credentialLabel}>命令</span>
            <span className={styles.credentialValue}>
              {commandOf(t, '')}
              {shown ? t.token : <Dots />}
            </span>
            <span className={styles.credentialActions}>
              <Button size="sm" aria-label={shown ? '隐藏令牌' : '显示令牌'} onClick={() => setShown(!shown)}>
                {shown ? '隐藏' : '显示'}
              </Button>
              <Button size="sm" aria-label="复制命令" onClick={() => void copy()}>
                复制
              </Button>
            </span>
          </div>
          <p className={styles.once}>
            {`令牌只能使用一次，${dateTime(t.expires_at)} 前有效。关闭后无法再次查看。`}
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
