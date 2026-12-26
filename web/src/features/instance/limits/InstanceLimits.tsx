import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { useBlocker } from '@tanstack/react-router';
import { useState } from 'react';
import {
  getInstanceLimitsOptions,
  getInstanceLimitsQueryKey,
  getOrgSettingsQueryKey,
  updateInstanceLimitsMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { InstanceLimitsOutputBody, UpdateInstanceLimitsInputBody } from '@/api/gen/types.gen';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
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
} from '@/features/settings/fields';
import styles from '@/features/settings/OrgSettings.module.css';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { bytes } from '@/lib/format';
import { Button, ConfirmDialog, Input, layout, useToast } from '@/ui';

interface Draft {
  /** File size limits as typed, in MiB. */
  fileDefault: string;
  fileDefaultReset: boolean;
  fileMax: string;
  fileMaxReset: boolean;
  reminders: number[];
  remindersReset: boolean;
  /** The version the draft started from, sent back with the save. */
  version: string;
}

function draftOf(l: InstanceLimitsOutputBody): Draft {
  return {
    fileDefault: toMiB(l.file_size_default.value),
    fileDefaultReset: false,
    fileMax: toMiB(l.file_size_max.value),
    fileMaxReset: false,
    reminders: l.expiry_reminders.value,
    remindersReset: false,
    version: l.version,
  };
}

/** 实例设置 / 全局上限与默认值: what every organization starts from, and how far it may go. */
export function InstanceLimits({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { data } = useSuspenseQuery(getInstanceLimitsOptions());
  const [draft, setDraft] = useState<Draft>(() => draftOf(data));
  const save = useMutation({
    ...updateInstanceLimitsMutation(),
    onSuccess: (next) => {
      qc.setQueryData(getInstanceLimitsQueryKey(), next);
      // Organization settings show the instance values as their defaults.
      void qc.invalidateQueries({ queryKey: getOrgSettingsQueryKey({ path: { org } }) });
      setDraft(draftOf(next));
    },
  });

  const maxBytes = parseMiB(draft.fileMax);
  const defaultBytes = parseMiB(draft.fileDefault);
  const maxDirty = draft.fileMaxReset || maxBytes !== data.file_size_max.value;
  const defaultDirty = draft.fileDefaultReset || defaultBytes !== data.file_size_default.value;
  const remindersDirty = draft.remindersReset || !sameDays(draft.reminders, data.expiry_reminders.value);
  const maxError = fileProblem(draft.fileMax) ?? fieldMessage(save.error, 'body.file_size_max');
  const defaultError =
    fileProblem(draft.fileDefault) ??
    (maxBytes !== undefined && defaultBytes !== undefined && defaultBytes > maxBytes
      ? tr('大于组织可设的最大值')
      : undefined) ??
    fieldMessage(save.error, 'body.file_size_default');
  const remindersError = remindersFieldError(save.error);
  const changes = Number(maxDirty) + Number(defaultDirty) + Number(remindersDirty);
  const invalid = Boolean((maxDirty || defaultDirty) && (maxError || defaultError));
  const formError =
    save.error &&
    !fieldMessage(save.error, 'body.file_size_max') &&
    !fieldMessage(save.error, 'body.file_size_default') &&
    !remindersError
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
    if (!changes || invalid) return;
    const body: UpdateInstanceLimitsInputBody = { version: draft.version };
    const reset: NonNullable<UpdateInstanceLimitsInputBody['reset']> = [];
    if (defaultDirty) {
      if (draft.fileDefaultReset) reset.push('file_size_default');
      else body.file_size_default = defaultBytes;
    }
    if (maxDirty) {
      if (draft.fileMaxReset) reset.push('file_size_max');
      else body.file_size_max = maxBytes;
    }
    if (remindersDirty) {
      if (draft.remindersReset) reset.push('expiry_reminders');
      else body.expiry_reminders = sortDays(draft.reminders);
    }
    if (reset.length) body.reset = reset;
    const count = changes;
    save.mutate({ body }, { onSuccess: () => toast(tr('已保存 {count} 项改动', { count })) });
  };

  const action = (
    <div className={layout.toolbar}>
      <Button disabled={!changes || save.isPending} onClick={() => setDraft(draftOf(data))}>
        {tr('放弃')}
      </Button>
      <Button variant="primary" disabled={!changes || invalid} pending={save.isPending} onClick={submit}>
        {tr('保存')}
      </Button>
    </div>
  );

  return (
    <InstanceFrame org={org} current="limits" action={action}>
      {formError && (
        <p role="alert" className={layout.errorText}>
          {formError}
        </p>
      )}
      <div className={styles.groups}>
        <Group title={tr('密钥')}>
          <Item
            label={tr('单个文件大小上限的默认值')}
            hint={tr('内置默认 {default}', { default: bytes(data.file_size_default.default) })}
            readOnly={false}
            error={defaultError}
            onReset={() =>
              edit({ fileDefault: toMiB(data.file_size_default.default), fileDefaultReset: true })
            }
            resetDisabled={draft.fileDefaultReset || defaultBytes === data.file_size_default.default}
          >
            {(ids) => (
              <MiBInput
                {...ids}
                value={draft.fileDefault}
                invalid={Boolean(defaultError)}
                onChange={(v) => edit({ fileDefault: v, fileDefaultReset: false })}
              />
            )}
          </Item>
          <Item
            label={tr('组织可设的最大值')}
            hint={tr('内置默认 {default}', { default: bytes(data.file_size_max.default) })}
            readOnly={false}
            error={maxError}
            onReset={() => edit({ fileMax: toMiB(data.file_size_max.default), fileMaxReset: true })}
            resetDisabled={draft.fileMaxReset || maxBytes === data.file_size_max.default}
          >
            {(ids) => (
              <MiBInput
                {...ids}
                value={draft.fileMax}
                invalid={Boolean(maxError)}
                onChange={(v) => edit({ fileMax: v, fileMaxReset: false })}
              />
            )}
          </Item>
        </Group>
        <Group title={tr('证书')}>
          <Item
            label={tr('证书到期提醒时间点的默认值')}
            hint={tr('内置默认 {default}', { default: daysText(data.expiry_reminders.default) })}
            readOnly={false}
            error={remindersError}
            onReset={() => edit({ reminders: data.expiry_reminders.default, remindersReset: true })}
            resetDisabled={draft.remindersReset || sameDays(draft.reminders, data.expiry_reminders.default)}
          >
            {({ id }) => (
              <DayList
                id={id}
                days={draft.reminders}
                editable
                onChange={(days) => edit({ reminders: days, remindersReset: false })}
              />
            )}
          </Item>
        </Group>
      </div>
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
    </InstanceFrame>
  );
}

function MiBInput({
  id,
  describedBy,
  value,
  invalid,
  onChange,
}: {
  id: string;
  describedBy: string;
  value: string;
  invalid: boolean;
  onChange: (value: string) => void;
}) {
  return (
    <span className={styles.control}>
      <Input
        id={id}
        mono
        inputMode="decimal"
        className={styles.number}
        value={value}
        invalid={invalid}
        aria-describedby={describedBy}
        onChange={(e) => onChange(e.target.value)}
      />
      <span>MiB</span>
    </span>
  );
}
