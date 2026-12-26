import { useQuery, useSuspenseQuery } from '@tanstack/react-query';
import { getMeOptions, getMetaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { hasCapability } from '@/features/session/session';
import { LanguageSelect } from '@/features/shell/LanguageMenu';
import { tr } from '@/i18n';
import { layout, Tag } from '@/ui';
import { CliLogins } from './CliLogins';
import { EmailSetting } from './EmailSetting';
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
    <section className={`${layout.island} ${styles.island}`} aria-label={tr('个人设置')} data-surface>
      <div className={styles.who}>
        <span className={styles.avatar} aria-hidden>
          {name.slice(0, 1).toUpperCase()}
        </span>
        <span className={styles.whoName}>{name}</span>
        {user.is_instance_admin && <Tag variant="weak">{tr('实例管理员')}</Tag>}
      </div>
      <dl className={styles.account}>
        {user.display_name && (
          <div className={styles.accountRow}>
            <dt>{tr('用户名')}</dt>
            <dd className={layout.mono}>{user.username}</dd>
          </div>
        )}
        <div className={styles.accountRow}>
          <dt>{tr('邮箱')}</dt>
          <EmailSetting />
        </div>
        <div className={styles.accountRow}>
          <dt>
            <label htmlFor="profile-language">{tr('语言')}</label>
          </dt>
          <dd>
            <LanguageSelect id="profile-language" />
          </dd>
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
