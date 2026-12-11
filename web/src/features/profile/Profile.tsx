import { useQuery, useSuspenseQuery } from '@tanstack/react-query';
import { getMeOptions, getMetaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { hasCapability } from '@/features/session/session';
import { EMPTY } from '@/lib/format';
import { layout, Tag } from '@/ui';
import { CliLogins } from './CliLogins';
import { PasswordForm } from './PasswordForm';
import styles from './Profile.module.css';
import { TotpSection } from './TotpSection';

/** 个人设置: the account, its password and its second factor. */
export function Profile() {
  const { data: me } = useSuspenseQuery(getMeOptions());
  const { data: meta } = useQuery(getMetaOptions());
  const user = me.user;
  const name = user.display_name || user.username;

  return (
    <section className={`${layout.island} ${styles.island}`} aria-label="个人设置">
      <div className={styles.who}>
        <span className={styles.avatar} aria-hidden>
          {name.slice(0, 1).toUpperCase()}
        </span>
        <span className={styles.whoName}>{name}</span>
        {user.is_instance_admin && <Tag variant="weak">实例管理员</Tag>}
      </div>
      <dl className={styles.account}>
        {user.display_name && (
          <div className={styles.accountRow}>
            <dt>用户名</dt>
            <dd className={layout.mono}>{user.username}</dd>
          </div>
        )}
        <div className={styles.accountRow}>
          <dt>邮箱</dt>
          <dd className={user.email ? undefined : layout.muted}>{user.email ?? EMPTY}</dd>
        </div>
      </dl>
      <div className={styles.columns}>
        {user.has_password && <PasswordForm />}
        <TotpSection />
      </div>
      {hasCapability(meta, 'cli') && <CliLogins />}
    </section>
  );
}
