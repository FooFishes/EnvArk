import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { addMonths, endOfDay, format, isValid, parse } from 'date-fns';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { createAppRoleMutation, updateAppRoleMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { AppRole, AppRoleSecretOutputBody, UpdateAppRoleInputBody } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, layout, Textarea, useToast } from '@/ui';
import { invalidateMembers } from '../access';
import { machineError, machineFieldError } from './errors';
import { firstInvalid, splitAllowlist } from './ip';
import styles from './Machines.module.css';
import { NAME_RULE, nameSchema } from './rules';

const MAX_ALLOWLIST = 50;
const MAX_RENEWALS = 100_000;
const DEFAULT_RENEWALS = '12';

/** The last moment of a picked calendar day, in local time. */
function dayEnd(value: string): Date | null {
  const d = parse(value, 'yyyy-MM-dd', new Date());
  return isValid(d) ? endOfDay(d) : null;
}

/** The form's rules; an edit may keep an expiry that has already passed. */
function schemaFor(keepExpiry?: string) {
  return z.object({
    name: nameSchema,
    allowlist: z.string().superRefine((v, ctx) => {
      const entries = splitAllowlist(v);
      const bad = firstInvalid(entries);
      if (entries.length === 0) ctx.addIssue({ code: 'custom', message: tr('至少填写一个 CIDR 或 IP 地址') });
      else if (bad)
        ctx.addIssue({
          code: 'custom',
          message: tr('{entry} 不是有效的 CIDR 或 IP 地址', { entry: bad.entry }),
        });
      else if (entries.length > MAX_ALLOWLIST)
        ctx.addIssue({ code: 'custom', message: tr('IP 白名单最多 50 项') });
    }),
    expires: z
      .string()
      .refine((v) => dayEnd(v) !== null, tr('未选择有效期'))
      .refine((v) => v === keepExpiry || (dayEnd(v)?.getTime() ?? 0) > Date.now(), tr('有效期须晚于现在')),
    maxRenewals: z
      .string()
      .trim()
      .refine(
        (v) => /^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= MAX_RENEWALS,
        tr('填写 1 至 100000 的整数'),
      ),
  });
}

type FormValues = z.input<ReturnType<typeof schemaFor>>;

/**
 * 新建 AppRole, or 编辑 an existing one: name, IP allowlist, expiry and the
 * renewal limit. Creating hands the new Secret to onCreated.
 */
export function AppRoleDialog({
  org,
  approle,
  open,
  onOpenChange,
  onCreated,
}: {
  org: string;
  /** The AppRole to edit; omitted to create one. */
  approle?: AppRole;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated?: (created: AppRoleSecretOutputBody) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const initialExpiry = approle ? format(new Date(approle.expires_at), 'yyyy-MM-dd') : undefined;
  const defaults: FormValues = approle
    ? {
        name: approle.name,
        allowlist: approle.ip_allowlist.join('\n'),
        expires: initialExpiry ?? '',
        maxRenewals: String(approle.max_renewals),
      }
    : {
        name: '',
        allowlist: '',
        expires: format(addMonths(new Date(), 6), 'yyyy-MM-dd'),
        maxRenewals: DEFAULT_RENEWALS,
      };
  const form = useForm<FormValues>({
    resolver: zodResolver(schemaFor(initialExpiry)),
    defaultValues: defaults,
  });

  const create = useMutation({
    ...createAppRoleMutation(),
    onSuccess: (out) => {
      void invalidateMembers(qc);
      close();
      onCreated?.(out);
    },
  });
  const version = useAtOpen(open, approle?.version);
  const update = useMutation({
    ...updateAppRoleMutation(),
    onSuccess: (r) => {
      void invalidateMembers(qc);
      close();
      toast(tr('已保存 {name}', { name: r.name }));
    },
  });
  const save = approle ? update : create;

  function close() {
    onOpenChange(false);
    form.reset(defaults);
    create.reset();
    update.reset();
  }

  const submit = form.handleSubmit((v) => {
    const entries = splitAllowlist(v.allowlist);
    const expiresAt = dayEnd(v.expires)?.toISOString() ?? '';
    const maxRenewals = Number(v.maxRenewals);
    if (!approle) {
      create.mutate({
        path: { org },
        body: {
          name: v.name.trim(),
          ip_allowlist: entries,
          expires_at: expiresAt,
          max_renewals: maxRenewals,
        },
      });
      return;
    }
    const body: UpdateAppRoleInputBody = {};
    if (v.name.trim() !== approle.name) body.name = v.name.trim();
    if (entries.join() !== approle.ip_allowlist.join()) body.ip_allowlist = entries;
    if (v.expires !== initialExpiry) body.expires_at = expiresAt;
    if (maxRenewals !== approle.max_renewals) body.max_renewals = maxRenewals;
    if (Object.keys(body).length === 0) {
      close();
      return;
    }
    update.mutate({ path: { org, approle: approle.id }, body: { ...body, version } });
  });

  const err = save.error;
  const errors = form.formState.errors;
  const nameError = errors.name?.message ?? machineFieldError(err, 'body.name');
  const allowlistError = errors.allowlist?.message ?? machineFieldError(err, 'body.ip_allowlist');
  const expiresError = errors.expires?.message ?? machineFieldError(err, 'body.expires_at');
  const renewalsError = errors.maxRenewals?.message ?? machineFieldError(err, 'body.max_renewals');
  const underFields = nameError || allowlistError || expiresError || renewalsError;
  const formError = err && !underFields ? machineError(err) : undefined;
  const reset = () => save.reset();

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={approle ? tr('编辑 AppRole') : tr('新建 AppRole')}
      meta={approle && <span className={styles.mono}>{approle.name}</span>}
      width={560}
      onSubmit={() => void submit()}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={save.isPending}>
            {approle ? tr('保存') : tr('新建')}
          </Button>
        </>
      }
    >
      {formError && (
        <p role="alert" className={layout.errorText}>
          {formError}
        </p>
      )}
      <Field label={tr('名称')} hint={NAME_RULE} error={nameError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoFocus
            autoComplete="off"
            placeholder="jenkins-deploy"
            aria-describedby={describedBy}
            invalid={invalid}
            {...form.register('name', { onChange: reset })}
          />
        )}
      </Field>
      <Field
        label={tr('IP 白名单')}
        hint={tr('每行一个 CIDR 或 IP 地址；来源不在白名单内时认证失败')}
        error={allowlistError}
      >
        {({ id, describedBy, invalid }) => (
          <Textarea
            id={id}
            mono
            rows={3}
            placeholder="10.0.8.0/24"
            aria-describedby={describedBy}
            invalid={invalid}
            {...form.register('allowlist', { onChange: reset })}
          />
        )}
      </Field>
      <div className={styles.pair}>
        <Field label={tr('有效期至')} hint={tr('当天结束时失效')} error={expiresError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              type="date"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('expires', { onChange: reset })}
            />
          )}
        </Field>
        <Field label={tr('最大续期次数')} hint={tr('用完后无法再登录与续期')} error={renewalsError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              inputMode="numeric"
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('maxRenewals', { onChange: reset })}
            />
          )}
        </Field>
      </div>
    </Dialog>
  );
}
