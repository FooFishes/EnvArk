import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import {
  confirmRootKeyRotationMutation,
  getRootKeyQueryKey,
  prepareRootKeyRotationMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { RootKey, RotationOutputBody } from '@/api/gen/types.gen';
import { downloadText } from '@/features/entry/download';
import { useReauth } from '@/features/project/Reauth';
import { errorMessage } from '@/lib/errors';
import { Button, CancelButton, Checkbox, ConfirmDialog, Dialog, layout, useToast } from '@/ui';
import styles from './RootKey.module.css';
import { Item } from './SwitchDialogs';

const ROTATE = '轮换根密钥';

/** 轮换根密钥: confirmed by name, then the new key is handed out once. */
export function RotateDialog({
  open,
  onOpenChange,
  onPrepared,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onPrepared: (out: RotationOutputBody) => void;
}) {
  const prepare = useMutation(prepareRootKeyRotationMutation());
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
        title="轮换根密钥？"
        description="生成新根密钥与新的急救恢复卡。完成轮换前，根密钥不变。"
        confirmLabel="生成新根密钥"
        confirmName={ROTATE}
        pending={prepare.isPending}
        error={prepare.isError ? errorMessage(prepare.error) : undefined}
        onConfirm={() =>
          void guard('轮换根密钥', async () => {
            const out = await prepare.mutateAsync({});
            onOpenChange(false);
            onPrepared(out);
          }).catch(() => {})
        }
      />
      {dialog}
    </>
  );
}

/**
 * The new root key or shares and the new recovery kit, shown this once. The
 * rotation happens when the administrator says the key is saved and the kit
 * is downloaded; closing before keeps the root key.
 */
export function RotateSaveDialog({
  rotation,
  custody,
  onClose,
}: {
  rotation?: RotationOutputBody;
  custody: RootKey['custody'];
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const [saved, setSaved] = useState(false);
  const [kit, setKit] = useState(false);
  const confirm = useMutation(confirmRootKeyRotationMutation());
  const { reset } = confirm;
  useEffect(() => {
    if (!rotation) return;
    reset();
    setSaved(false);
    setKit(false);
  }, [rotation, reset]);

  const shares = rotation?.shares ?? [];
  const key = rotation?.root_key;
  const threshold = rotation?.threshold ?? 0;
  const items = key
    ? [{ label: '新根密钥', value: key }]
    : shares.map((s, i) => ({ label: `新分片 ${i + 1}`, value: s }));
  const download = () => {
    if (key) {
      downloadText('envark-root-key.txt', `ENVARK_MASTER_KEY=${key}\n`);
      return;
    }
    downloadText('envark-unseal-shares.txt', `${shares.map((s, i) => `分片 ${i + 1}  ${s}`).join('\n')}\n`);
  };
  const what =
    custody === 'auto'
      ? '完成轮换后，把新根密钥写入部署的 ENVARK_MASTER_KEY，再重启全部服务端。'
      : key
        ? '完成轮换后，其他服务端进入封存状态，用新根密钥解封。'
        : `每名实例管理员保管一个新分片。完成轮换后，其他服务端进入封存状态，输入其中任意 ${threshold} 个新分片解封。`;

  return (
    <Dialog
      open={rotation !== undefined}
      onOpenChange={(o) => !o && onClose()}
      title={key ? '保存新根密钥' : '保存新分片'}
      width={640}
      actions={
        <>
          <CancelButton onClick={onClose} />
          <Button
            variant="primary"
            size="lg"
            disabled={!(saved && kit)}
            pending={confirm.isPending}
            onClick={() =>
              rotation &&
              confirm.mutate(
                {
                  path: { rotation: rotation.rotation_id },
                  body: key ? { root_key: key } : { shares: shares.slice(0, threshold) },
                },
                {
                  onSuccess: (rk) => {
                    qc.setQueryData(getRootKeyQueryKey(), rk);
                    toast('根密钥已轮换');
                    onClose();
                  },
                },
              )
            }
          >
            完成轮换
          </Button>
        </>
      }
    >
      {rotation && (
        <div className={styles.body}>
          <p className={styles.text}>{what}</p>
          <div className={styles.items}>
            {items.map((it) => (
              <Item key={it.label} label={it.label} value={it.value} />
            ))}
          </div>
          <div className={styles.downloads}>
            <Button size="sm" variant="secondary" onClick={download}>
              {key ? '下载新根密钥' : '下载新分片'}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              onClick={() => {
                downloadText(rotation.kit_file_name, rotation.kit);
                setKit(true);
              }}
            >
              下载新的急救恢复卡
            </Button>
          </div>
          <p className={styles.text}>轮换前生成的快照，仍用原来的急救恢复卡恢复。</p>
          <Checkbox
            checked={saved}
            onCheckedChange={setSaved}
            label={key ? '我已保存新根密钥' : '我已保存全部新分片'}
          />
          <p className={styles.text}>关闭后无法再次查看。完成轮换前关闭，根密钥不变。</p>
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
