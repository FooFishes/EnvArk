import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  confirmCustodySwitchMutation,
  getRootKeyQueryKey,
  prepareCustodySwitchMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { SwitchOutputBody } from '@/api/gen/types.gen';
import { downloadText } from '@/features/entry/download';
import { Dots } from '@/features/project/bits';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage } from '@/lib/errors';
import {
  Button,
  CancelButton,
  Checkbox,
  ConfirmDialog,
  CopyButton,
  copyText,
  Dialog,
  Field,
  FilterChip,
  Input,
  layout,
  REVEAL_FOR,
  RevealButton,
  useToast,
} from '@/ui';
import styles from './RootKey.module.css';

const MANUAL = tr('手动解封');
const AUTO = tr('自动');

/** What the switch handed out, waiting to be saved before it takes effect. */
export interface Prepared {
  custody: 'auto' | 'manual';
  out: SwitchOutputBody;
  /** Shares that unseal, when the key was cut into shares. */
  threshold?: number;
}

/** 切换为手动解封: the whole key or shares, then the confirmation by name. */
export function ManualDialog({
  open,
  onOpenChange,
  onPrepared,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onPrepared: (p: Prepared) => void;
}) {
  const [split, setSplit] = useState(true);
  const [shares, setShares] = useState('5');
  const [threshold, setThreshold] = useState('3');
  const [typed, setTyped] = useState('');
  const prepare = useMutation(prepareCustodySwitchMutation());
  const { reset } = prepare;
  const { guard, dialog } = useReauth();
  useEffect(() => {
    if (!open) return;
    reset();
    setSplit(true);
    setShares('5');
    setThreshold('3');
    setTyped('');
  }, [open, reset]);

  const n = Number(shares);
  const k = Number(threshold);
  const sharesError =
    split && !(Number.isInteger(n) && n >= 2 && n <= 10)
      ? tr('分片数量为 2 到 10')
      : fieldMessage(prepare.error, 'body.shares');
  const thresholdError =
    split && !sharesError && !(Number.isInteger(k) && k >= 2 && k <= n)
      ? tr('解封所需分片为 2 到 {n}', { n })
      : fieldMessage(prepare.error, 'body.threshold');
  const failed =
    prepare.isError && !(prepare.error instanceof ApiError && prepare.error.fields.length > 0)
      ? errorMessage(prepare.error)
      : undefined;
  const ready = typed === MANUAL && !(split && (sharesError || thresholdError));

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={onOpenChange}
        title={tr('切换为手动解封')}
        width={520}
        onSubmit={() => {
          if (!ready) return;
          void guard(tr('切换为手动解封'), async () => {
            const out = await prepare.mutateAsync({
              body: split ? { custody: 'manual', shares: n, threshold: k } : { custody: 'manual' },
            });
            onOpenChange(false);
            onPrepared({ custody: 'manual', out, threshold: split ? k : undefined });
          }).catch(() => {});
        }}
        actions={
          <>
            <CancelButton onClick={() => onOpenChange(false)} />
            <Button type="submit" variant="primary" size="lg" disabled={!ready} pending={prepare.isPending}>
              {split ? tr('生成分片') : tr('显示根密钥')}
            </Button>
          </>
        }
      >
        <div className={styles.body}>
          <p className={styles.text}>
            {tr(
              '切换后，服务端每次重启都处于封存状态，由实例管理员在解封页面输入根密钥或分片。根密钥本身不更换。',
            )}
          </p>
          <fieldset className={styles.chips}>
            <legend>{tr('解封方式')}</legend>
            <FilterChip pressed={split} onClick={() => setSplit(true)}>
              {tr('分片||many')}
            </FilterChip>
            <FilterChip pressed={!split} onClick={() => setSplit(false)}>
              {tr('完整根密钥')}
            </FilterChip>
          </fieldset>
          {split && (
            <div className={styles.pair}>
              <Field label={tr('分片数量')} error={sharesError}>
                {({ id, describedBy, invalid }) => (
                  <Input
                    id={id}
                    size="lg"
                    inputMode="numeric"
                    aria-describedby={describedBy}
                    invalid={invalid}
                    value={shares}
                    onChange={(e) => setShares(e.target.value)}
                  />
                )}
              </Field>
              <Field label={tr('解封所需分片')} error={thresholdError}>
                {({ id, describedBy, invalid }) => (
                  <Input
                    id={id}
                    size="lg"
                    inputMode="numeric"
                    aria-describedby={describedBy}
                    invalid={invalid}
                    value={threshold}
                    onChange={(e) => setThreshold(e.target.value)}
                  />
                )}
              </Field>
            </div>
          )}
          <Field label={tr('输入 {word} 以确认', { word: MANUAL })}>
            {({ id }) => (
              <Input
                id={id}
                size="lg"
                autoComplete="off"
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
              />
            )}
          </Field>
          {failed && (
            <p role="alert" className={layout.errorText}>
              {failed}
            </p>
          )}
        </div>
      </Dialog>
      {dialog}
    </>
  );
}

/** 切换为自动: the root key is handed out to set in the deployment. */
export function AutoDialog({
  open,
  onOpenChange,
  onPrepared,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onPrepared: (p: Prepared) => void;
}) {
  const prepare = useMutation(prepareCustodySwitchMutation());
  const { reset } = prepare;
  const { guard, dialog } = useReauth();
  useEffect(() => {
    if (open) reset();
  }, [open, reset]);
  return (
    <>
      <ConfirmDialog
        open={open}
        onOpenChange={onOpenChange}
        title={tr('切换为自动保管？')}
        description={tr('切换后，服务端重启时从部署中的 ENVARK_MASTER_KEY 读取根密钥，不再需要解封。')}
        confirmLabel={tr('显示根密钥')}
        confirmName={AUTO}
        pending={prepare.isPending}
        error={prepare.isError ? errorMessage(prepare.error) : undefined}
        onConfirm={() =>
          void guard(tr('切换为自动保管'), async () => {
            const out = await prepare.mutateAsync({ body: { custody: 'auto' } });
            onOpenChange(false);
            onPrepared({ custody: 'auto', out });
          }).catch(() => {})
        }
      />
      {dialog}
    </>
  );
}

/** One value handed out: dots until shown, shown for a short while. */
export function Item({ label, value }: { label: string; value: string }) {
  const toast = useToast();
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
  const copy = async () => {
    const ok = await copyText(value);
    if (!ok) toast(tr('无法写入剪贴板'));
    return ok;
  };
  return (
    <div className={styles.item}>
      <span className={styles.itemLabel}>{label}</span>
      <span className={styles.itemValue}>{shown ? value : <Dots />}</span>
      <span className={styles.itemActions}>
        <RevealButton
          size="sm"
          shown={shown}
          aria-label={shown ? tr('隐藏{label}', { label }) : tr('显示{label}', { label })}
          onClick={() => setShown(!shown)}
        />
        <CopyButton size="sm" aria-label={tr('复制{label}', { label })} onCopy={copy} />
      </span>
    </div>
  );
}

/**
 * The root key or the shares, shown this once. The switch takes effect when
 * the administrator says they are saved; closing before keeps the custody.
 */
export function SaveDialog({ prepared, onClose }: { prepared?: Prepared; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [saved, setSaved] = useState(false);
  const confirm = useMutation(confirmCustodySwitchMutation());
  const { reset } = confirm;
  useEffect(() => {
    if (!prepared) return;
    reset();
    setSaved(false);
  }, [prepared, reset]);

  const shares = prepared?.out.shares ?? [];
  const key = prepared?.out.root_key;
  const items = key
    ? [{ label: tr('根密钥'), value: key }]
    : shares.map((s, i) => ({ label: tr('分片 {i}', { i: i + 1 }), value: s }));
  const download = () => {
    if (key) {
      downloadText('envark-root-key.txt', `ENVARK_MASTER_KEY=${key}\n`);
      return;
    }
    downloadText(
      'envark-unseal-shares.txt',
      `${shares.map((s, i) => tr('分片 {i}  {s}', { i: i + 1, s })).join('\n')}\n`,
    );
  };

  return (
    <Dialog
      open={prepared !== undefined}
      onOpenChange={(o) => !o && onClose()}
      title={key ? tr('保存根密钥') : tr('保存分片')}
      width={640}
      actions={
        <>
          <CancelButton onClick={onClose} />
          <Button
            variant="primary"
            size="lg"
            disabled={!saved}
            pending={confirm.isPending}
            onClick={() =>
              prepared &&
              confirm.mutate(
                { path: { switch: prepared.out.switch_id } },
                {
                  onSuccess: (rk) => {
                    qc.setQueryData(getRootKeyQueryKey(), rk);
                    toast(prepared.custody === 'manual' ? tr('已切换为手动解封') : tr('已切换为自动保管'));
                    onClose();
                  },
                },
              )
            }
          >
            {tr('完成切换')}
          </Button>
        </>
      }
    >
      {prepared && (
        <div className={styles.body}>
          <p className={styles.text}>
            {prepared.custody === 'auto'
              ? tr('把根密钥写入部署的 ENVARK_MASTER_KEY，下次重启服务端时生效。')
              : key
                ? tr('解封时输入这把根密钥。请保存在服务端以外的地方。')
                : tr('每名实例管理员保管一个分片，解封时输入其中任意 {threshold} 个。', {
                    threshold: prepared.threshold,
                  })}
          </p>
          <div className={styles.items}>
            {items.map((it) => (
              <Item key={it.label} label={it.label} value={it.value} />
            ))}
          </div>
          <div>
            <Button size="sm" variant="secondary" onClick={download}>
              {tr('下载')}
            </Button>
          </div>
          <Checkbox
            checked={saved}
            onCheckedChange={setSaved}
            label={key ? tr('我已保存根密钥') : tr('我已保存全部分片')}
          />
          <p className={styles.text}>{tr('关闭后无法再次查看。完成切换前关闭，保管方式不变。')}</p>
          {confirm.isError && (
            <p role="alert" className={layout.errorText}>
              {errorMessage(confirm.error)}
            </p>
          )}
        </div>
      )}
    </Dialog>
  );
}
