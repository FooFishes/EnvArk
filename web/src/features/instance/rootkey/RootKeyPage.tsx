import { useQuery, useSuspenseQuery } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useState } from 'react';
import { getOrgAccessOptions, getRootKeyOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { RootKey, RotationOutputBody } from '@/api/gen/types.gen';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { permission } from '@/features/session/session';
import { Button, Tag } from '@/ui';
import styles from './RootKey.module.css';
import { RotateDialog, RotateSaveDialog } from './RotateDialogs';
import { AutoDialog, ManualDialog, type Prepared, SaveDialog } from './SwitchDialogs';

const sourceNames: Record<RootKey['source'], string> = {
  env: '环境变量 ENVARK_MASTER_KEY',
  file: '文件 ENVARK_MASTER_KEY_FILE',
  none: '解封页面输入',
};

/** What the deployment must change before the next restart, if anything. */
function restartNotice(rk: RootKey): string | undefined {
  if (rk.deploy_stale) {
    const name = rk.source === 'file' ? 'ENVARK_MASTER_KEY_FILE' : 'ENVARK_MASTER_KEY';
    return `根密钥已轮换，部署中的 ${name} 仍是原来的根密钥。重启服务端前，在部署中改为新根密钥，否则服务端无法启动。`;
  }
  if (rk.custody === 'manual' && rk.source !== 'none') {
    const name = rk.source === 'file' ? 'ENVARK_MASTER_KEY_FILE' : 'ENVARK_MASTER_KEY';
    return `重启服务端前，从部署中删除 ${name}，否则服务端无法启动。`;
  }
  if (rk.custody === 'auto' && rk.source === 'none') {
    return '重启服务端前，在部署中设置 ENVARK_MASTER_KEY，否则服务端无法启动。';
  }
  return undefined;
}

/** 实例设置 / 根密钥: how the root key is kept, never the key itself. */
export function RootKeyPage({ org }: { org: string }) {
  const { data: rk } = useSuspenseQuery(getRootKeyOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const editable = permission(access, 'instance.root_key') === 'edit';
  const [open, setOpen] = useState<'manual' | 'auto' | 'rotate'>();
  const [prepared, setPrepared] = useState<Prepared>();
  const [rotation, setRotation] = useState<RotationOutputBody>();
  const manual = rk.custody === 'manual';
  const notice = restartNotice(rk);

  const action = editable ? (
    <div className={styles.actions}>
      <Button variant="secondary" onClick={() => setOpen('rotate')}>
        轮换根密钥
      </Button>
      <Button variant="secondary" onClick={() => setOpen(manual ? 'auto' : 'manual')}>
        {manual ? '切换为自动保管' : '切换为手动解封'}
      </Button>
    </div>
  ) : (
    <Tag variant="weak">只读</Tag>
  );

  return (
    <InstanceFrame org={org} current="root-key" action={action}>
      <div className={styles.page}>
        {notice && (
          <p role="alert" className={styles.notice}>
            <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
            {notice}
          </p>
        )}
        <dl className={styles.props}>
          <dt>保管方式</dt>
          <dd>{manual ? '手动解封' : '自动'}</dd>
          <dt>根密钥来源</dt>
          <dd>{manual ? sourceNames.none : sourceNames[rk.source === 'none' ? 'env' : rk.source]}</dd>
          {manual && (
            <>
              <dt>解封方式</dt>
              <dd>
                {rk.shares > 0 ? `分片，共 ${rk.shares} 片，任意 ${rk.threshold} 片可以解封` : '完整根密钥'}
              </dd>
            </>
          )}
        </dl>
      </div>
      <ManualDialog
        open={open === 'manual'}
        onOpenChange={(o) => !o && setOpen(undefined)}
        onPrepared={setPrepared}
      />
      <AutoDialog
        open={open === 'auto'}
        onOpenChange={(o) => !o && setOpen(undefined)}
        onPrepared={setPrepared}
      />
      <SaveDialog prepared={prepared} onClose={() => setPrepared(undefined)} />
      <RotateDialog
        open={open === 'rotate'}
        onOpenChange={(o) => !o && setOpen(undefined)}
        onPrepared={setRotation}
      />
      <RotateSaveDialog rotation={rotation} custody={rk.custody} onClose={() => setRotation(undefined)} />
    </InstanceFrame>
  );
}
