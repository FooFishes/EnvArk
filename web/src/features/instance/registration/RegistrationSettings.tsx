import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import {
  getMetaQueryKey,
  getRegistrationSettingsOptions,
  getRegistrationSettingsQueryKey,
  updateRegistrationSettingsMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { layout, Switch, useToast } from '@/ui';
import styles from './Registration.module.css';

/** 实例设置 / 注册: whether anyone may register, or accounts come from invitations only. */
export function RegistrationSettings({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { data } = useSuspenseQuery(getRegistrationSettingsOptions());
  const save = useMutation({
    ...updateRegistrationSettingsMutation(),
    onSuccess: (next) => {
      qc.setQueryData(getRegistrationSettingsQueryKey(), next);
      // The login page offers 注册 by what the instance metadata says.
      void qc.invalidateQueries({ queryKey: getMetaQueryKey() });
      toast(next.open ? tr('已开放注册') : tr('已关闭注册'));
    },
    onError: () => void qc.invalidateQueries({ queryKey: getRegistrationSettingsQueryKey() }),
  });

  return (
    <InstanceFrame org={org} current="registration">
      <div className={styles.setting}>
        {save.isError && (
          <p role="alert" className={layout.errorText}>
            {errorMessage(save.error)}
          </p>
        )}
        <Switch
          checked={data.open}
          disabled={save.isPending || (!data.open && Boolean(data.missing))}
          label={tr('开放注册')}
          onCheckedChange={(open) => save.mutate({ body: { open, version: data.version } })}
        />
        <p className={layout.muted}>
          {data.open
            ? tr('任何人都可以用邮箱注册账号；注册后不属于任何组织，加入组织仍需要邀请')
            : tr('只有收到组织邀请的人可以创建账号')}
        </p>
        {data.missing === 'mail_not_configured' && (
          <p className={styles.missing}>
            {tr('注册链接通过邮件发送，需要先配置邮件发信')}
            <Link to="/o/$org/instance/mail" params={{ org }} className={styles.link}>
              {tr('配置邮件发信')}
            </Link>
          </p>
        )}
        {data.missing === 'public_url_missing' && (
          <p className={styles.missing}>{tr('需要先在服务端设置公开地址 ENVARK_PUBLIC_URL')}</p>
        )}
      </div>
    </InstanceFrame>
  );
}
