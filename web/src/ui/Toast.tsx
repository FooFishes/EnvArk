import { Toast } from '@base-ui/react/toast';
import type { ReactNode } from 'react';
import styles from './Toast.module.css';
import { TooltipProvider } from './Tooltip';

function Toasts() {
  const { toasts } = Toast.useToastManager();
  return (
    <Toast.Portal>
      <Toast.Viewport className={styles.viewport}>
        {toasts.map((t) => (
          <Toast.Root key={t.id} toast={t} swipeDirection={['right', 'up']} className={styles.toast}>
            <svg viewBox="0 0 24 24" width="20" height="20" fill="none" className={styles.ok} aria-hidden>
              <circle
                className={styles.track}
                cx="12"
                cy="12"
                r="10.5"
                stroke="currentColor"
                strokeWidth="1.5"
              />
              <circle
                className={styles.time}
                cx="12"
                cy="12"
                r="10.5"
                pathLength="1"
                stroke="currentColor"
                strokeWidth="1.5"
              />
              <path
                className={styles.check}
                d="M7.6 12.4l3 3 5.8-6.4"
                stroke="currentColor"
                strokeWidth="2.2"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            </svg>
            <Toast.Title render={<span />} />
          </Toast.Root>
        ))}
      </Toast.Viewport>
    </Toast.Portal>
  );
}

export function ToastProvider({ children }: { children: ReactNode }) {
  return (
    <Toast.Provider timeout={3000}>
      <TooltipProvider delay={350} closeDelay={60}>
        {children}
      </TooltipProvider>
      <Toasts />
    </Toast.Provider>
  );
}

/** Shows a completion message: 已保存 3 项改动, 已复制. Errors are not toasts. */
export function useToast() {
  const manager = Toast.useToastManager();
  return (title: string) => manager.add({ title });
}
