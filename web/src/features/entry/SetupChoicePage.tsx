import { Link } from '@tanstack/react-router';
import { ArchiveRestore, PackagePlus } from 'lucide-react';
import { tr } from '@/i18n';
import { EntryPage, entryStyles as styles } from './EntryLayout';

/** First run: start a new instance, or restore one from a snapshot when backup is delivered. */
export function SetupChoicePage({ canRestore }: { canRestore: boolean }) {
  return (
    <EntryPage wide language>
      <h1 className={styles.title}>{tr('初始化实例')}</h1>
      <div className={styles.choices}>
        <Link to="/setup/new" className={styles.choice}>
          <span className={styles.choiceIcon} aria-hidden>
            <PackagePlus size={20} strokeWidth={1.8} />
          </span>
          <strong className={styles.choiceTitle}>{tr('新建实例')}</strong>
          <span className={styles.choiceText}>
            {tr('设置实例管理员账号，创建第一个组织，下载急救恢复卡')}
          </span>
        </Link>
        {canRestore && (
          <Link to="/setup/restore" className={styles.choice}>
            <span className={styles.choiceIcon} aria-hidden>
              <ArchiveRestore size={20} strokeWidth={1.8} />
            </span>
            <strong className={styles.choiceTitle}>{tr('从快照恢复')}</strong>
            <span className={styles.choiceText}>{tr('上传快照包与急救恢复卡，恢复旧实例的全部数据')}</span>
          </Link>
        )}
      </div>
    </EntryPage>
  );
}
