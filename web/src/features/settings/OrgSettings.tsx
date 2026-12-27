import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { useBlocker } from '@tanstack/react-router';
import { useState } from 'react';
import {
  getMetaOptions,
  getOrgAccessOptions,
  getOrgSettingsOptions,
  getOrgSettingsQueryKey,
  updateOrgSettingsMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { OrgSettingsOutputBody, UpdateOrgSettingsInputBody } from '@/api/gen/types.gen';
import { visibleOrgSettings } from '@/features/shell/access';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { bytes } from '@/lib/format';
import { ChangeBar, ConfirmDialog, Input, layout, useToast } from '@/ui';
import {
  draftHooks,
  ExpiryWebhooks,
  hasHookError,
  hooksBody,
  hooksDirty,
  type WebhookDraft,
} from './ExpiryWebhooks';
import {
  DayList,
  daysText,
  fileProblem,
  Group,
  Item,
  parseMiB,
  remindersFieldError,
  sameDays,
  sortDays,
  toMiB,
} from './fields';
import styles from './OrgSettings.module.css';

interface Draft {
  /** File size limit as typed, in MiB. */
  file: string;
  fileReset: boolean;
  reminders: number[];
  remindersReset: boolean;
  hooks: WebhookDraft[];
  /** The version the draft started from, sent back with the save. */
  version: string;
}

function draftOf(s: OrgSettingsOutputBody): Draft {
  return {
    file: s.file_size_limit ? toMiB(s.file_size_limit.value) : '',
    fileReset: false,
    reminders: s.expiry_reminders?.value ?? [],
    remindersReset: false,
    hooks: draftHooks(s.expiry_webhooks),
    version: s.version,
  };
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
    (file?.editable ? fileProblem(draft.file, file.max) : undefined) ??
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
    if (!changes || (fileDirty && fileProblem(draft.file, file?.max))) return;
    const body: UpdateOrgSettingsInputBody = { version: draft.version };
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
    save.mutate({ path: { org }, body }, { onSuccess: () => toast(tr('已保存 {count} 项改动', { count })) });
  };

  return (
    <section className={`${layout.island} ${styles.island}`} aria-label={tr('组织设置')} data-surface>
      {formError && (
        <p role="alert" className={layout.errorText}>
          {formError}
        </p>
      )}
      <div className={styles.groups}>
        {file && (
          <Group title={tr('密钥')}>
            <Item
              label={tr('单个文件的大小上限')}
              hint={
                file.limited
                  ? tr('默认 {default}，组织设置的值超过实例上限，按 {max} 生效', {
                      default: bytes(file.default),
                      max: bytes(file.max ?? file.value),
                    })
                  : tr('默认 {default}', { default: bytes(file.default) })
              }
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
          <Group title={tr('证书')}>
            <Item
              label={tr('证书到期提醒的时间点')}
              hint={tr('默认 {default}', { default: daysText(reminders.default) })}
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
      {editable && (
        <ChangeBar
          className={styles.changes}
          count={changes}
          blocked={Boolean(fileDirty && fileProblem(draft.file, file?.max))}
          pending={save.isPending}
          onDiscard={() => setDraft(draftOf(data))}
          onSave={submit}
        />
      )}
      <ConfirmDialog
        open={blocker.status === 'blocked'}
        onOpenChange={(o) => {
          if (!o && blocker.status === 'blocked') blocker.reset();
        }}
        title={tr('放弃未保存的改动？')}
        description={tr('{changes} 项改动尚未保存', { changes })}
        confirmLabel={tr('放弃')}
        onConfirm={() => blocker.status === 'blocked' && blocker.proceed()}
      />
    </section>
  );
}
