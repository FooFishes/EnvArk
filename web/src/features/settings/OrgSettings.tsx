import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { useBlocker } from '@tanstack/react-router';
import { X } from 'lucide-react';
import { type KeyboardEvent, type ReactNode, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  getMetaOptions,
  getOrgAccessOptions,
  getOrgSettingsOptions,
  getOrgSettingsQueryKey,
  updateOrgSettingsMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { OrgSettingsOutputBody, UpdateOrgSettingsInputBody } from '@/api/gen/types.gen';
import { visibleOrgSettings } from '@/features/shell/access';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { bytes } from '@/lib/format';
import { Button, ConfirmDialog, EnvAddChip, Input, layout, Tag, useToast } from '@/ui';
import {
  draftHooks,
  ExpiryWebhooks,
  hasHookError,
  hooksBody,
  hooksDirty,
  type WebhookDraft,
} from './ExpiryWebhooks';
import styles from './OrgSettings.module.css';

const MiB = 1024 * 1024;
/** Bounds the server accepts for the file size limit, in bytes. */
const FILE_MIN = 1024;
const FILE_MAX = 100 * MiB;
const MAX_REMINDERS = 10;
/** The earliest reminder point the server accepts, in days before expiry. */
const MAX_REMINDER_DAYS = 365;
const reminderDaysProblem = `仅限 1 至 ${MAX_REMINDER_DAYS} 的整数`;

interface Draft {
  /** File size limit as typed, in MiB. */
  file: string;
  fileReset: boolean;
  reminders: number[];
  remindersReset: boolean;
  hooks: WebhookDraft[];
}

/** MiB with up to four decimals, without trailing zeros. */
const toMiB = (n: number) => String(Number((n / MiB).toFixed(4)));

function draftOf(s: OrgSettingsOutputBody): Draft {
  return {
    file: s.file_size_limit ? toMiB(s.file_size_limit.value) : '',
    fileReset: false,
    reminders: s.expiry_reminders?.value ?? [],
    remindersReset: false,
    hooks: draftHooks(s.expiry_webhooks),
  };
}

/** Bytes for a typed MiB value, or undefined when it is not a number. */
function parseMiB(text: string): number | undefined {
  if (!/^\d+(\.\d+)?$/.test(text.trim())) return undefined;
  return Math.round(Number(text) * MiB);
}

function fileProblem(text: string): string | undefined {
  const n = parseMiB(text);
  if (n === undefined) return '仅限数字';
  if (n < FILE_MIN || n > FILE_MAX) return '超出 1 KiB 至 100 MiB 的范围';
  return undefined;
}

const sortDays = (days: number[]) => [...new Set(days)].sort((a, b) => b - a);
const sameDays = (a: number[], b: number[]) => {
  const x = sortDays(a);
  const y = sortDays(b);
  return x.length === y.length && x.every((d, i) => d === y[i]);
};
const daysText = (days: number[]) => `${sortDays(days).join('、')} 天`;

/** The server's error about the reminder points: the list, or one day of it (body.expiry_reminders[i]). */
function remindersFieldError(err: unknown): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const f = err.fields.find(
    (x) => x.location === 'body.expiry_reminders' || x.location.startsWith('body.expiry_reminders['),
  );
  if (!f) return undefined;
  return f.code === 'out_of_range' ? reminderDaysProblem : errorMessage(err);
}

/** 组织设置: the organization's limits and defaults, one section per settings group. */
export function OrgSettings({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const { data } = useSuspenseQuery(getOrgSettingsOptions({ path: { org } }));
  const visible = visibleOrgSettings(meta, access);
  const file = visible.has('file_size_limit') ? data.file_size_limit : undefined;
  const reminders = visible.has('expiry_reminders') ? data.expiry_reminders : undefined;
  const webhooks = visible.has('expiry_reminders') ? data.expiry_webhooks : undefined;

  const [draft, setDraft] = useState<Draft>(() => draftOf(data));
  const save = useMutation({
    ...updateOrgSettingsMutation(),
    onSuccess: (next) => {
      qc.setQueryData(getOrgSettingsQueryKey({ path: { org } }), next);
      setDraft(draftOf(next));
    },
  });

  const fileBytes = parseMiB(draft.file);
  const fileDirty = Boolean(file?.editable) && (draft.fileReset || fileBytes !== file?.value);
  const fileError =
    (file?.editable ? fileProblem(draft.file) : undefined) ??
    fieldMessage(save.error, 'body.file_size_limit');
  const remindersDirty =
    Boolean(reminders?.editable) &&
    (draft.remindersReset || !sameDays(draft.reminders, reminders?.value ?? []));
  const remindersError = remindersFieldError(save.error);
  const webhooksDirty = Boolean(webhooks?.editable) && hooksDirty(draft.hooks, webhooks);
  const changes = Number(fileDirty) + Number(remindersDirty) + Number(webhooksDirty);
  const editable = Boolean(file?.editable || reminders?.editable || webhooks?.editable);
  const formError =
    save.error &&
    !fieldMessage(save.error, 'body.file_size_limit') &&
    !remindersError &&
    !hasHookError(save.error)
      ? errorMessage(save.error)
      : undefined;

  const blocker = useBlocker({
    shouldBlockFn: () => changes > 0,
    enableBeforeUnload: () => changes > 0,
    withResolver: true,
  });

  const edit = (next: Partial<Draft>) => {
    save.reset();
    setDraft((d) => ({ ...d, ...next }));
  };

  const submit = () => {
    if (!changes || (fileDirty && fileProblem(draft.file))) return;
    const body: UpdateOrgSettingsInputBody = {};
    const reset: NonNullable<UpdateOrgSettingsInputBody['reset']> = [];
    if (fileDirty) {
      if (draft.fileReset) reset.push('file_size_limit');
      else body.file_size_limit = fileBytes;
    }
    if (remindersDirty) {
      if (draft.remindersReset) reset.push('expiry_reminders');
      else body.expiry_reminders = sortDays(draft.reminders);
    }
    if (webhooksDirty) body.expiry_webhooks = hooksBody(draft.hooks);
    if (reset.length) body.reset = reset;
    const count = changes;
    save.mutate({ path: { org }, body }, { onSuccess: () => toast(`已保存 ${count} 项改动`) });
  };

  return (
    <section className={`${layout.island} ${styles.island}`} aria-label="组织设置" data-surface>
      {editable && (
        <div className={layout.toolbar}>
          {formError && (
            <p role="alert" className={layout.errorText}>
              {formError}
            </p>
          )}
          <span className={layout.spacer} />
          <Button disabled={!changes || save.isPending} onClick={() => setDraft(draftOf(data))}>
            放弃
          </Button>
          <Button
            variant="primary"
            disabled={!changes || Boolean(fileDirty && fileProblem(draft.file))}
            pending={save.isPending}
            onClick={submit}
          >
            保存
          </Button>
        </div>
      )}

      <div className={styles.groups}>
        {file && (
          <Group title="密钥">
            <Item
              label="单个文件的大小上限"
              hint={`默认 ${bytes(file.default)}`}
              readOnly={!file.editable}
              error={file.editable ? fileError : undefined}
              onReset={file.editable ? () => edit({ file: toMiB(file.default), fileReset: true }) : undefined}
              resetDisabled={draft.fileReset || fileBytes === file.default}
            >
              {({ id, describedBy }) => (
                <span className={styles.control}>
                  <Input
                    id={id}
                    mono
                    inputMode="decimal"
                    className={styles.number}
                    value={draft.file}
                    disabled={!file.editable}
                    invalid={Boolean(file.editable && fileError)}
                    aria-describedby={describedBy}
                    onChange={(e) => edit({ file: e.target.value, fileReset: false })}
                  />
                  <span>MiB</span>
                </span>
              )}
            </Item>
          </Group>
        )}
        {reminders && (
          <Group title="证书">
            <Item
              label="证书到期提醒的时间点"
              hint={`默认 ${daysText(reminders.default)}`}
              readOnly={!reminders.editable}
              error={remindersError}
              onReset={
                reminders.editable
                  ? () => edit({ reminders: reminders.default, remindersReset: true })
                  : undefined
              }
              resetDisabled={draft.remindersReset || sameDays(draft.reminders, reminders.default)}
            >
              {({ id }) => (
                <DayList
                  id={id}
                  days={reminders.editable ? draft.reminders : reminders.value}
                  editable={reminders.editable}
                  onChange={(days) => edit({ reminders: days, remindersReset: false })}
                />
              )}
            </Item>
            {webhooks && (
              <ExpiryWebhooks
                org={org}
                setting={webhooks}
                draft={draft.hooks}
                saveError={save.error}
                onChange={(hooks) => edit({ hooks })}
              />
            )}
          </Group>
        )}
      </div>

      <ConfirmDialog
        open={blocker.status === 'blocked'}
        onOpenChange={(o) => {
          if (!o && blocker.status === 'blocked') blocker.reset();
        }}
        title="放弃未保存的改动？"
        description={`${changes} 项改动尚未保存`}
        confirmLabel="放弃"
        onConfirm={() => blocker.status === 'blocked' && blocker.proceed()}
      />
    </section>
  );
}

function Group({ title, children }: { title: string; children: ReactNode }) {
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

function Item({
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
function DayList({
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
    <span className={styles.days}>
      {sorted.map((d) =>
        editable ? (
          <span key={d} className={styles.dayChip}>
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
          sorted.length < MAX_REMINDERS && <EnvAddChip id={id} onClick={() => setDraft('')} />
        ) : (
          <Input
            id={id}
            size="inline"
            mono
            autoFocus
            inputMode="numeric"
            aria-label="提前天数"
            placeholder="天数"
            className={styles.dayInput}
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
