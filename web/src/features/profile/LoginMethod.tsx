import { LockKeyhole } from 'lucide-react';
import { useId } from 'react';
import type { User } from '@/api/gen/types.gen';
import { IdpIcon } from '@/features/session/IdpIcon';
import { tr } from '@/i18n';
import { ChangePassword } from './PasswordForm';
import styles from './Profile.module.css';

/** 登录方式: an account logs in either through one identity provider or with a password. */
export function LoginMethod({ user }: { user: User }) {
  const headingId = useId();
  if (!user.idp && !user.has_password) return null;

  return (
    <section className={styles.section} aria-labelledby={headingId}>
      <h2 id={headingId} className={styles.sectionTitle}>
        {tr('登录方式')}
      </h2>
      <ul className={styles.tiles}>
        <li className={styles.tile}>
          {user.idp ? (
            <>
              <span className={styles.tileLogo}>
                <IdpIcon name={user.idp.name} />
              </span>
              <div className={styles.tileText}>
                <span className={styles.tileName} title={user.idp.name}>
                  {user.idp.name}
                </span>
                <span className={styles.tileMeta}>{tr('单点登录')}</span>
              </div>
            </>
          ) : (
            <>
              <LockKeyhole size={18} strokeWidth={1.8} className={styles.tileIcon} aria-hidden />
              <div className={styles.tileText}>
                <span className={styles.tileName}>{tr('密码')}</span>
                <span className={styles.tileMeta}>{tr('本地账号')}</span>
              </div>
              <ChangePassword />
            </>
          )}
        </li>
      </ul>
    </section>
  );
}
