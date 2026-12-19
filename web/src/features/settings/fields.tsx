/**
 * Parts shared by the pages of limits and defaults: 组织设置 and the instance
 * page 全局上限与默认值.
 */
import { X } from 'lucide-react';
import { type KeyboardEvent, type ReactNode, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import { errorMessage } from '@/lib/errors';
import { useFlipChips } from '@/lib/flip';
import { bytes } from '@/lib/format';
import { Button, EnvAddChip, Input, Tag } from '@/ui';
import styles from './OrgSettings.module.css';

export const MiB = 1024 * 1024;
/** Bounds the server accepts for the file size limit, in bytes. */
export const FILE_MIN = 1024;
export const FILE_MAX = 100 * MiB;
const MAX_REMINDERS = 10;
/** The earliest reminder point the server accepts, in days before expiry. */
const MAX_REMINDER_DAYS = 365;
const reminderDaysProblem = `仅限 1 至 ${MAX_REMINDER_DAYS} 的整数`;

/** MiB with up to four decimals, without trailing zeros. */
export const toMiB = (n: number) => String(Number((n / MiB).toFixed(4)));

/** Bytes for a typed MiB value, or undefined when it is not a number. */
export function parseMiB(text: string): number | undefined {
  if (!/^\d+(\.\d+)?$/.test(text.trim())) return undefined;
  return Math.round(Number(text) * MiB);
}

/** What is wrong with a typed file size limit; max is the largest the server accepts. */
export function fileProblem(text: string, max = FILE_MAX): string | undefined {
  const n = parseMiB(text);
  if (n === undefined) return '仅限数字';
  if (n < FILE_MIN || n > max) return `超出 1 KiB 至 ${bytes(max)} 的范围`;
  return undefined;
}

export const sortDays = (days: number[]) => [...new Set(days)].sort((a, b) => b - a);
export const sameDays = (a: number[], b: number[]) => {
  const x = sortDays(a);
  const y = sortDays(b);
  return x.length === y.length && x.every((d, i) => d === y[i]);
};
export const daysText = (days: number[]) => `${sortDays(days).join('、')} 天`;

/** The server's error about the reminder points: the list, or one day of it (body.expiry_reminders[i]). */
export function remindersFieldError(err: unknown): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const f = err.fields.find(
    (x) => x.location === 'body.expiry_reminders' || x.location.startsWith('body.expiry_reminders['),
  );
  if (!f) return undefined;
  return f.code === 'out_of_range' ? reminderDaysProblem : errorMessage(err);
}

export function Group({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section className={styles.group} aria-labelledby={id}>
      <h2 id={id} className={styles.groupTitle}>
        {title}
      </h2>
      {children}
    </section>
  );
}

export function Item({
  label,
  hint,
  readOnly,
  error,
  onReset,
  resetDisabled,
  children,
}: {
  label: string;
  hint: string;
  readOnly: boolean;
  error?: string;
  onReset?: () => void;
  resetDisabled: boolean;
  children: (ids: { id: string; describedBy: string }) => ReactNode;
}) {
  const id = useId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  return (
    <div className={styles.item}>
      <div className={styles.itemLabel}>
        <span className={styles.labelLine}>
          <label htmlFor={id} className={styles.label}>
            {label}
          </label>
          {readOnly && <Tag variant="weak">只读</Tag>}
        </span>
        <span id={hintId} className={styles.hint}>
          {hint}
        </span>
      </div>
      <div className={styles.itemValue}>
        {children({ id, describedBy: error ? `${hintId} ${errorId}` : hintId })}
        {error && (
          <span id={errorId} className={styles.error}>
            {error}
          </span>
        )}
      </div>
      <div className={styles.itemAction}>
        {onReset && (
          <Button size="sm" disabled={resetDisabled} onClick={onReset}>
            恢复默认
          </Button>
        )}
      </div>
    </div>
  );
}

/** Days before expiry as tags; editable lists remove a day with its x and add one with 添加. */
export function DayList({
  id,
  days,
  editable,
  onChange,
}: {
  id: string;
  days: number[];
  editable: boolean;
  onChange: (days: number[]) => void;
}) {
  const [draft, setDraft] = useState<string | null>(null);
  const list = useFlipChips<HTMLSpanElement>();
  const [problem, setProblem] = useState<string>();
  const sorted = sortDays(days);

  const commit = (): boolean => {
    const text = (draft ?? '').trim();
    if (!text) return true;
    const n = Number(text);
    if (!/^\d+$/.test(text) || n < 1 || n > MAX_REMINDER_DAYS) {
      setProblem(reminderDaysProblem);
      return false;
    }
    if (!sorted.includes(n)) onChange([...sorted, n]);
    setProblem(undefined);
    return true;
  };

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      if (commit()) setDraft(null);
    }
    if (e.key === 'Escape') {
      setDraft(null);
      setProblem(undefined);
    }
  };

  return (
    <span ref={list} className={styles.days}>
      {sorted.map((d) =>
        editable ? (
          <span key={d} className={styles.dayChip} data-flip={d}>
            {d} 天
            <button
              type="button"
              className={styles.remove}
              aria-label={`移除 ${d} 天`}
              onClick={() => onChange(sorted.filter((x) => x !== d))}
            >
              <X size={12} strokeWidth={2.6} aria-hidden />
            </button>
          </span>
        ) : (
          <Tag key={d}>{d} 天</Tag>
        ),
      )}
      {editable &&
        (draft === null ? (
          sorted.length < MAX_REMINDERS && (
            <EnvAddChip id={id} data-flip="+add" onClick={() => setDraft('')} />
          )
        ) : (
          <Input
            id={id}
            size="chip"
            mono
            autoFocus
            data-flip="+draft"
            inputMode="numeric"
            aria-label="提前天数"
            placeholder="天数"
            invalid={Boolean(problem)}
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              setProblem(undefined);
            }}
            onKeyDown={onKey}
            onBlur={() => commit() && setDraft(null)}
          />
        ))}
      {problem && <span className={styles.error}>{problem}</span>}
    </span>
  );
}
