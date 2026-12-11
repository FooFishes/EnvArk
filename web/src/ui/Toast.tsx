import { Toast } from '@base-ui/react/toast';
import { Check } from 'lucide-react';
import type { ReactNode } from 'react';
import styles from './Toast.module.css';

function Toasts() {
  const { toasts } = Toast.useToastManager();
  return (
    <Toast.Portal>
      <Toast.Viewport className={styles.viewport}>
        {toasts.map((t) => (
          <Toast.Root key={t.id} toast={t} className={styles.toast}>
            <Check size={15} strokeWidth={2.6} className={styles.ok} aria-hidden />
            <Toast.Title />
          </Toast.Root>
        ))}
      </Toast.Viewport>
    </Toast.Portal>
  );
}

export function ToastProvider({ children }: { children: ReactNode }) {
  return (
    <Toast.Provider timeout={3000}>
      {children}
      <Toasts />
    </Toast.Provider>
  );
}

/** Shows a completion message: 已保存 3 项改动, 已复制. Errors are not toasts. */
export function useToast() {
  const manager = Toast.useToastManager();
  return (title: string) => manager.add({ title });
}
