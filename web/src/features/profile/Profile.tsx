import { useQuery, useSuspenseQuery } from '@tanstack/react-query';
import { getMeOptions, getMetaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { hasCapability } from '@/features/session/session';
import { LanguageSelect } from '@/features/shell/LanguageMenu';
import { tr } from '@/i18n';
import { layout, Tag } from '@/ui';
import { Agents } from './Agents';
import { CliLogins } from './CliLogins';
import { EmailSetting } from './EmailSetting';
import { LoginMethod } from './LoginMethod';
import styles from './Profile.module.css';
import { TotpSection } from './TotpSection';

/** 个人设置: who the user is on the left, how they log in on the right. */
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
        <div className={styles.names}>
          <div className={styles.nameLine}>
            <h2 className={styles.name}>{name}</h2>
            {user.is_instance_admin && <Tag variant="weak">{tr('实例管理员')}</Tag>}
          </div>
          {user.display_name && <span className={styles.username}>{`@${user.username}`}</span>}
        </div>
        <dl className={styles.facts}>
          <div className={styles.fact}>
            <dt>{tr('邮箱')}</dt>
            <EmailSetting />
          </div>
          <div className={styles.fact}>
            <dt>
              <label htmlFor="profile-language">{tr('语言')}</label>
            </dt>
            <dd>
              <LanguageSelect id="profile-language" />
            </dd>
          </div>
        </dl>
      </div>
      <div className={styles.access}>
        <LoginMethod user={user} />
        <TotpSection />
        {hasCapability(meta, 'cli') && <CliLogins />}
        {meta?.mcp && <Agents />}
      </div>
    </section>
  );
}
