import { AlertDialog } from '@base-ui/react/alert-dialog';
import { Dialog as BaseDialog } from '@base-ui/react/dialog';
import clsx from 'clsx';
import { Check, X } from 'lucide-react';
import {
  type CSSProperties,
  createContext,
  type FormEvent,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from 'react';
import { tr } from '@/i18n';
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
  /** No head and no margins, for a palette that draws its own; the title is only read out. */
  bare?: boolean;
  /**
   * The form has content not yet saved: closing asks before dropping it.
   * Without it, a form dialog compares its fields with how they were when it
   * opened; false never asks.
   */
  dirty?: boolean;
  children: ReactNode;
}

/** The values of the fields in a dialog, to tell whether the user changed any. */
function fieldValues(root: HTMLElement | null): string {
  if (!root) return '';
  const parts: string[] = [];
  for (const el of root.querySelectorAll<HTMLElement>(
    'input, textarea, select, [aria-checked], [aria-pressed]',
  )) {
    if (el instanceof HTMLInputElement) {
      if (el.type === 'hidden' || el.type === 'file') continue;
      parts.push(el.type === 'checkbox' || el.type === 'radio' ? String(el.checked) : el.value);
    } else if (el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement) parts.push(el.value);
    else parts.push(`${el.getAttribute('aria-checked') ?? ''}${el.getAttribute('aria-pressed') ?? ''}`);
  }
  return parts.join('\u0000');
}

/** Lets 取消 in a dialog footer ask before dropping unsaved content. */
const CloseGuard = createContext<((close: () => void) => void) | null>(null);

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
  bare,
  dirty,
  children,
}: DialogProps) {
  // The close waiting for 放弃 while there is unsaved content.
  const [pendingClose, setPendingClose] = useState<(() => void) | null>(null);
  const popupRef = useRef<HTMLDivElement | null>(null);
  const initial = useRef<string | null>(null);
  const isForm = Boolean(onSubmit);
  // One function for as long as the dialog lives: a new one on each render
  // would measure anew, from whatever was pressed inside the dialog last.
  const attach = useCallback((el: HTMLDivElement | null) => {
    popupRef.current = el;
    return dialogPopup(el);
  }, []);
  // How the fields were once the dialog opened and set its starting values.
  useEffect(() => {
    initial.current = null;
    if (!open || !isForm || dirty !== undefined) return;
    let second = 0;
    const first = requestAnimationFrame(() => {
      second = requestAnimationFrame(() => {
        initial.current = fieldValues(popupRef.current);
      });
    });
    return () => {
      cancelAnimationFrame(first);
      cancelAnimationFrame(second);
    };
  }, [open, isForm, dirty]);
  const changed = () =>
    dirty ?? (initial.current !== null && fieldValues(popupRef.current) !== initial.current);
  const guard = (close: () => void) => {
    if (changed()) setPendingClose(() => close);
    else close();
  };
  const inner = (
    <>
      <div className={clsx(styles.body, ruled && styles.ruled, bare && styles.bare)}>{children}</div>
      {(summary || actions) && (
        <div className={styles.foot}>
          <div className={styles.summary}>{summary}</div>
          {actions}
        </div>
      )}
    </>
  );
  return (
    <CloseGuard.Provider value={guard}>
      <BaseDialog.Root
        open={open}
        onOpenChange={(o) => (o ? onOpenChange(true) : guard(() => onOpenChange(false)))}
      >
        <BaseDialog.Portal>
          <BaseDialog.Backdrop className={styles.backdrop} />
          <BaseDialog.Popup
            ref={attach}
            className={clsx(styles.popup, pinTop && styles.pinTop)}
            data-pin-top={pinTop ? '' : undefined}
            style={width ? ({ '--dialog-width': `${width}px` } as CSSProperties) : undefined}
          >
            <div className={styles.content}>
              {bare ? (
                <BaseDialog.Title className="sr-only">{title}</BaseDialog.Title>
              ) : (
                <div className={styles.head}>
                  <BaseDialog.Title className={styles.title}>{title}</BaseDialog.Title>
                  {meta && <div className={styles.meta}>{meta}</div>}
                  <BaseDialog.Close
                    className={styles.close}
                    render={
                      <IconButton label={tr('关闭')} size="sm">
                        <X size={15} strokeWidth={2.2} aria-hidden />
                      </IconButton>
                    }
                  />
                </div>
              )}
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
            </div>
          </BaseDialog.Popup>
        </BaseDialog.Portal>
      </BaseDialog.Root>
      <ConfirmDialog
        open={pendingClose !== null}
        onOpenChange={(o) => !o && setPendingClose(null)}
        title={tr('放弃未保存的内容？')}
        description={tr('关闭后，已填写的内容不会保留。')}
        confirmLabel={tr('放弃')}
        danger
        onConfirm={() => {
          const close = pendingClose;
          setPendingClose(null);
          close?.();
        }}
      />
    </CloseGuard.Provider>
  );
}

/** The cancel button of a dialog footer. */
export function CancelButton({ onClick }: { onClick: () => void }) {
  const guard = useContext(CloseGuard);
  return (
    <Button variant="secondary" size="lg" onClick={() => (guard ? guard(onClick) : onClick())}>
      {tr('取消')}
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
  /** For a short question: a narrow dialog whose two buttons share its width. */
  compact?: boolean;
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
  compact,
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
        <AlertDialog.Popup
          ref={dialogPopup}
          className={clsx(styles.popup, styles.confirm, compact && styles.compact)}
        >
          <form
            className={styles.content}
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
                <Field label={tr('输入 {word} 以确认', { word: confirmName })}>
                  {({ id }) => (
                    <span className={styles.trace}>
                      {/* The name lies faintly in the field and is written over letter by letter. */}
                      <span className={styles.traceName} aria-hidden>
                        <span className={styles.traceDone}>{typed}</span>
                        {confirmName.startsWith(typed) && confirmName.slice(typed.length)}
                      </span>
                      <Input
                        id={id}
                        size="lg"
                        mono
                        autoComplete="off"
                        value={typed}
                        invalid={!confirmName.startsWith(typed)}
                        onChange={(e) => setTyped(e.target.value)}
                      />
                      {typed === confirmName && (
                        <Check size={16} strokeWidth={2.6} className={styles.traceOk} aria-hidden />
                      )}
                    </span>
                  )}
                </Field>
              )}
              <Reveal show={Boolean(error)} gap={12}>
                <p className={styles.error}>{error}</p>
              </Reveal>
            </div>
            <div className={styles.confirmFoot}>
              <AlertDialog.Close render={<Button variant="secondary" size="lg" />}>
                {tr('取消')}
              </AlertDialog.Close>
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
