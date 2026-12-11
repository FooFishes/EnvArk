import { useNavigate } from '@tanstack/react-router';
import { Button, layout } from '@/ui';
import { EntryPage, Stepper, entryStyles as styles } from './EntryLayout';

const STEPS = ['上传快照包', '上传急救恢复卡', '恢复数据'];

/**
 * First run, restore from a snapshot. Opens only when the server delivers
 * backup; the restore requests are not in the API contract yet.
 */
export function SetupRestorePage() {
  const navigate = useNavigate();
  return (
    <EntryPage wide>
      <h1 className={styles.title}>从快照恢复</h1>
      <Stepper label="恢复步骤" steps={STEPS} current={0} />
      <div className={styles.footer}>
        <Button size="lg" onClick={() => void navigate({ to: '/setup' })}>
          上一步
        </Button>
        <span className={layout.spacer} />
      </div>
    </EntryPage>
  );
}
