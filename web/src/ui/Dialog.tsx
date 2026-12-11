import { AlertDialog } from '@base-ui/react/alert-dialog';
import { Dialog as BaseDialog } from '@base-ui/react/dialog';
import clsx from 'clsx';
import { X } from 'lucide-react';
import { type CSSProperties, type FormEvent, type ReactNode, useState } from 'react';
import { dialogPopup } from '@/lib/motion';
import { Button, IconButton } from './Button';
import styles from './Dialog.module.css';
import { Field, Input } from './Field';
import { Reveal } from './Reveal';

interface DialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Verb and object: 引用密钥, 新建项目. */
  title: ReactNode;
  /** Where the action happens: project, environment chip, path. */
  meta?: ReactNode;
  /** Left side of the footer: the selection summary. */
  summary?: ReactNode;
  /** Right side of the footer: cancel and the main button. */
  actions?: ReactNode;
  width?: number;
  /** Draws a line between the head and the body, for list dialogs. */
  ruled?: boolean;
  /** Wraps body and footer in a form; Enter submits. */
  onSubmit?: (e: FormEvent<HTMLFormElement>) => void;
  /**
   * Holds the dialog's top edge in place, for a dialog whose list grows and
   * shrinks while the user types: the field stays put and only the bottom moves.
   */
  pinTop?: boolean;
  children: ReactNode;
}

/** A dialog for a task with several steps or fields. Esc and the close button cancel. */
export function Dialog({
  open,
  onOpenChange,
  title,
  meta,
  summary,
  actions,
  width,
  ruled,
  onSubmit,
  pinTop,
  children,
}: DialogProps) {
  const inner = (
    <>
      <div className={clsx(styles.body, ruled && styles.ruled)}>{children}</div>
      {(summary || actions) && (
        <div className={styles.foot}>
          <div className={styles.summary}>{summary}</div>
          {actions}
        </div>
      )}
    </>
  );
  return (
    <BaseDialog.Root open={open} onOpenChange={(o) => onOpenChange(o)}>
      <BaseDialog.Portal>
        <BaseDialog.Backdrop className={styles.backdrop} />
        <BaseDialog.Popup
          ref={dialogPopup}
          className={clsx(styles.popup, pinTop && styles.pinTop)}
          data-pin-top={pinTop ? '' : undefined}
          style={width ? ({ '--dialog-width': `${width}px` } as CSSProperties) : undefined}
        >
          <div className={styles.head}>
            <BaseDialog.Title className={styles.title}>{title}</BaseDialog.Title>
            {meta && <div className={styles.meta}>{meta}</div>}
            <BaseDialog.Close
              className={styles.close}
              render={
                <IconButton label="关闭" size="sm">
                  <X size={15} strokeWidth={2.2} aria-hidden />
                </IconButton>
              }
            />
          </div>
          {onSubmit ? (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                onSubmit(e);
              }}
              style={{ display: 'contents' }}
            >
              {inner}
            </form>
          ) : (
            inner
          )}
        </BaseDialog.Popup>
      </BaseDialog.Portal>
    </BaseDialog.Root>
  );
}

/** The cancel button of a dialog footer. */
export function CancelButton({ onClick }: { onClick: () => void }) {
  return (
    <Button variant="secondary" size="lg" onClick={onClick}>
      取消
    </Button>
  );
}

interface ConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** A question naming the action and the object: 删除密钥 PG_URL？ */
  title: ReactNode;
  /** One sentence on the consequence. */
  description?: ReactNode;
  /** Uses the same verb as the title: 删除. */
  confirmLabel: string;
  /** Danger styling for irreversible actions; otherwise the primary button. */
  danger?: boolean;
  /** For large deletions: the name to type before the button enables. */
  confirmName?: string;
  /** Keeps the confirm button disabled, e.g. while there is nothing to confirm. */
  confirmDisabled?: boolean;
  pending?: boolean;
  error?: ReactNode;
  onConfirm: () => void;
  children?: ReactNode;
}

/** A small confirmation before an action that cannot be undone. */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  danger,
  confirmName,
  confirmDisabled,
  pending,
  error,
  onConfirm,
  children,
}: ConfirmDialogProps) {
  const [typed, setTyped] = useState('');
  const ready = !confirmDisabled && (!confirmName || typed === confirmName);
  return (
    <AlertDialog.Root
      open={open}
      onOpenChange={(o) => {
        if (!o) setTyped('');
        onOpenChange(o);
      }}
    >
      <AlertDialog.Portal>
        <AlertDialog.Backdrop className={styles.backdrop} />
        <AlertDialog.Popup ref={dialogPopup} className={clsx(styles.popup, styles.confirm)}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (ready && !pending) onConfirm();
            }}
          >
            <div className={styles.confirmBody}>
              <AlertDialog.Title className={styles.title}>{title}</AlertDialog.Title>
              {description && (
                <AlertDialog.Description className={styles.confirmText}>
                  {description}
                </AlertDialog.Description>
              )}
              {children}
              {confirmName && (
                <Field label={`输入 ${confirmName} 以确认`}>
                  {({ id }) => (
                    <Input
                      id={id}
                      size="lg"
                      mono
                      autoComplete="off"
                      value={typed}
                      onChange={(e) => setTyped(e.target.value)}
                    />
                  )}
                </Field>
              )}
              <Reveal show={Boolean(error)} gap={12}>
                <p className={styles.error}>{error}</p>
              </Reveal>
            </div>
            <div className={styles.confirmFoot}>
              <AlertDialog.Close render={<Button variant="secondary" size="lg" />}>取消</AlertDialog.Close>
              <Button
                type="submit"
                variant={danger ? 'danger' : 'primary'}
                size="lg"
                disabled={!ready}
                pending={pending}
              >
                {confirmLabel}
              </Button>
            </div>
          </form>
        </AlertDialog.Popup>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}
