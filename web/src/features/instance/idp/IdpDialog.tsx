import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useEffect } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { z } from 'zod';
import {
  createIdentityProviderMutation,
  listIdentityProvidersQueryKey,
  listLoginProvidersQueryKey,
  updateIdentityProviderMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { IdentityProvider } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { messageFor } from '@/lib/errors';
import { useAtOpen } from '@/lib/version';
import {
  Button,
  CancelButton,
  CopyButton,
  copyText,
  Dialog,
  Field,
  Input,
  layout,
  Tag,
  useToast,
} from '@/ui';
import { checkFailure, idpError, idpFieldError } from './errors';
import styles from './Idp.module.css';

/** Like the server: https, or http to this machine for a local test provider. */
function validIssuer(raw: string): boolean {
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return false;
  }
  if (!u.host || u.search || u.hash || u.username || u.password) return false;
  if (u.protocol === 'https:') return true;
  return u.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(u.hostname);
}

function schemaFor(creating: boolean) {
  return z.object({
    name: z.string().trim().min(1, tr('名称不能为空')).max(64, tr('名称最多 64 个字符')),
    issuer: z
      .string()
      .trim()
      .min(1, tr('Issuer URL 不能为空'))
      .refine(validIssuer, tr('Issuer URL 需为 https 地址')),
    client_id: z.string().trim().min(1, tr('Client ID 不能为空')),
    client_secret: creating ? z.string().min(1, tr('Client Secret 不能为空')) : z.string(),
  });
}

type FormValues = z.input<ReturnType<typeof schemaFor>>;

const empty: FormValues = { name: '', issuer: '', client_id: '', client_secret: '' };

/**
 * 新增 or 修改身份提供方. The server checks the provider before saving; when
 * the check fails nothing is saved and the dialog says why.
 */
export function IdpDialog({
  open,
  provider,
  callbackUrl,
  onOpenChange,
}: {
  open: boolean;
  /** The provider to change; absent when adding one. */
  provider?: IdentityProvider;
  callbackUrl?: string;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const creating = !provider;
  const form = useForm<FormValues>({ resolver: zodResolver(schemaFor(creating)), defaultValues: empty });

  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, provider);
  const version = loaded?.version;
  useEffect(() => {
    if (open)
      form.reset(
        loaded
          ? { name: loaded.name, issuer: loaded.issuer, client_id: loaded.client_id, client_secret: '' }
          : empty,
      );
  }, [open, loaded, form]);

  const done = (message: string) => {
    void qc.invalidateQueries({ queryKey: listIdentityProvidersQueryKey() });
    void qc.invalidateQueries({ queryKey: listLoginProvidersQueryKey() });
    onOpenChange(false);
    toast(message);
  };
  const create = useMutation({
    ...createIdentityProviderMutation(),
    onSuccess: (p) => done(tr('已新增身份提供方 {name}', { name: p.name })),
  });
  const update = useMutation({
    ...updateIdentityProviderMutation(),
    onSuccess: (p) => done(tr('已修改身份提供方 {name}', { name: p.name })),
  });
  const save = provider ? update : create;

  const close = () => {
    create.reset();
    update.reset();
    onOpenChange(false);
  };

  const submit = form.handleSubmit((v) => {
    const body = {
      name: v.name.trim(),
      issuer: v.issuer.trim(),
      client_id: v.client_id.trim(),
      client_secret: v.client_secret || undefined,
    };
    if (provider) update.mutate({ path: { id: provider.id }, body: { ...body, version } });
    else create.mutate({ body });
  });

  const name = useWatch({ control: form.control, name: 'name' }).trim();
  const err = save.error;
  const failed = checkFailure(err);
  const formError = failed ? undefined : idpError(err);
  const errors = form.formState.errors;
  const fieldError = (f: keyof FormValues) => errors[f]?.message ?? idpFieldError(err, f);
  const reset = () => save.reset();

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={provider ? tr('修改身份提供方 {name}', { name: provider.name }) : tr('新增身份提供方')}
      meta={<Tag variant="weak">OIDC</Tag>}
      width={560}
      onSubmit={() => void submit()}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={save.isPending}>
            {tr('保存')}
          </Button>
        </>
      }
    >
      <div className={styles.body}>
        {failed && (
          <div role="alert" className={styles.alert}>
            <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
            <div className={styles.alertText}>
              <strong>{messageFor('idp_check_failed')}</strong>
              <span>{failed}</span>
            </div>
          </div>
        )}
        {formError && (
          <p role="alert" className={layout.errorText}>
            {formError}
          </p>
        )}
        <Field
          label={tr('名称')}
          hint={tr('登录页面显示为「使用 {name} 登录」', { name: name || tr('名称') })}
          error={fieldError('name')}
        >
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              autoFocus
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('name', { onChange: reset })}
            />
          )}
        </Field>
        <Field label="Issuer URL" error={fieldError('issuer')}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoComplete="off"
              spellCheck={false}
              placeholder="https://auth.example.com/application/o/envark/"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('issuer', { onChange: reset })}
            />
          )}
        </Field>
        <Field label="Client ID" error={fieldError('client_id')}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoComplete="off"
              spellCheck={false}
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('client_id', { onChange: reset })}
            />
          )}
        </Field>
        <Field
          label="Client Secret"
          hint={provider ? tr('留空则不修改') : undefined}
          error={fieldError('client_secret')}
        >
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              type="password"
              autoComplete="new-password"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('client_secret', { onChange: reset })}
            />
          )}
        </Field>
        <Field label={tr('回调地址')} hint={tr('在身份提供方中登记此地址')}>
          {({ id, describedBy }) => (
            <div className={styles.callback}>
              <Input
                id={id}
                size="lg"
                mono
                readOnly
                aria-describedby={describedBy}
                value={callbackUrl ?? '—'}
              />
              <CopyButton
                variant="secondary"
                size="lg"
                disabled={!callbackUrl}
                onCopy={() => copyText(callbackUrl ?? '')}
              />
            </div>
          )}
        </Field>
      </div>
    </Dialog>
  );
}
