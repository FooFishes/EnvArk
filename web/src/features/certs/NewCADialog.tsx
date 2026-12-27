import { useMutation, useQueryClient } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useEffect, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import { createCaMutation, getCaQueryKey, listCasQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import type { Ca } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { Button, CancelButton, Dialog, Field, Input, NativeSelect, useToast } from '@/ui';
import { shortDate } from './CertList';
import styles from './Certs.module.css';
import { type CAAlgorithm, caAlgorithms } from './labels';

const namePattern = /^[a-z0-9][a-z0-9-]{0,62}$/;

/** 新建 CA: a root CA, or an intermediate CA below a CA that has not expired. */
export function NewCADialog({
  org,
  cas,
  parent: defaultParent,
  open,
  onOpenChange,
  onCreated,
}: {
  org: string;
  cas: Ca[];
  /** The CA to sign the new one; absent makes a root CA by default. */
  parent?: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (name: string) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const parentId = useId();
  const [parent, setParent] = useState(defaultParent ?? '');
  const [name, setName] = useState('');
  const [commonName, setCommonName] = useState('');
  const [organization, setOrganization] = useState('');
  const [description, setDescription] = useState('');
  const [algorithm, setAlgorithm] = useState<CAAlgorithm>('ecdsa-p256');
  const [days, setDays] = useState('');
  const [submitted, setSubmitted] = useState(false);
  const create = useMutation(createCaMutation());
  const parents = cas.filter((c) => !c.revoked_at && Date.parse(c.not_after) > Date.now());
  const upper = cas.find((c) => c.name === parent);

  useEffect(() => {
    if (!open) return;
    setParent(defaultParent ?? '');
    setName('');
    setCommonName('');
    setOrganization('');
    setDescription('');
    setAlgorithm('ecdsa-p256');
    setDays('');
    setSubmitted(false);
    create.reset();
  }, [open, defaultParent, create.reset]);

  const fieldCode = (location: string) =>
    create.error instanceof ApiError
      ? create.error.fields.find((f) => f.location === location)?.code
      : undefined;
  const local = {
    name: submitted && !namePattern.test(name.trim()) ? 'invalid_ca_name' : undefined,
    cn: submitted && !commonName.trim() ? 'required' : undefined,
    days:
      submitted &&
      days !== '' &&
      !(Number.isInteger(Number(days)) && Number(days) >= 1 && Number(days) <= 7300)
        ? 'invalid_validity'
        : undefined,
  };
  const message = (code: string | undefined) => (code ? messageFor(code) : undefined);
  const nameError = message(local.name ?? fieldCode('body.name'));
  const cnError = local.cn ? tr('填写通用名称') : message(fieldCode('body.common_name'));
  const daysError = message(local.days ?? fieldCode('body.validity_days'));
  const parentError = message(fieldCode('body.parent'));
  const formError =
    create.isError && !(create.error instanceof ApiError && create.error.fields.length > 0)
      ? errorMessage(create.error)
      : undefined;

  const submit = () => {
    setSubmitted(true);
    create.reset();
    if (!namePattern.test(name.trim()) || !commonName.trim()) return;
    if (days !== '' && !(Number.isInteger(Number(days)) && Number(days) >= 1 && Number(days) <= 7300)) return;
    create.mutate(
      {
        path: { org },
        body: {
          name: name.trim(),
          parent: parent || undefined,
          common_name: commonName.trim(),
          organization: organization.trim() || undefined,
          description: description.trim() || undefined,
          algorithm,
          validity_days: days === '' ? undefined : Number(days),
        },
      },
      {
        onSuccess: (c) => {
          void qc.invalidateQueries({ queryKey: listCasQueryKey({ path: { org } }) });
          if (c.parent)
            void qc.invalidateQueries({ queryKey: getCaQueryKey({ path: { org, ca: c.parent } }) });
          toast(tr('已新建 CA {name}', { name: c.name }));
          onOpenChange(false);
          onCreated(c.name);
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('新建 CA')}
      width={560}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            {tr('新建')}
          </Button>
        </>
      }
    >
      {formError && (
        <p role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {formError}
        </p>
      )}
      <div className={styles.fieldRow}>
        <label className={styles.label} htmlFor={parentId}>
          {tr('上级 CA')}
        </label>
        <NativeSelect
          id={parentId}
          value={parent}
          aria-invalid={parentError ? true : undefined}
          onChange={(e) => {
            setParent(e.target.value);
            create.reset();
          }}
        >
          <option value="">{tr('无，新建根 CA')}</option>
          {parents.map((c) => (
            <option key={c.name} value={c.name}>
              {c.name}
            </option>
          ))}
        </NativeSelect>
        {parentError && <p className={styles.error}>{parentError}</p>}
      </div>
      <Field label={tr('名称')} hint={tr('小写字母、数字与连字符（-），例如 acme-root')} error={nameError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoComplete="off"
            value={name}
            invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => {
              setName(e.target.value);
              create.reset();
            }}
          />
        )}
      </Field>
      <Field
        label={tr('通用名称（CN）')}
        hint={tr('写进证书主题，例如 Acme Internal Root CA')}
        error={cnError}
      >
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            autoComplete="off"
            value={commonName}
            invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => setCommonName(e.target.value)}
          />
        )}
      </Field>
      <Field label={tr('组织（O）')} error={undefined}>
        {({ id, describedBy }) => (
          <Input
            id={id}
            size="lg"
            autoComplete="off"
            value={organization}
            aria-describedby={describedBy}
            onChange={(e) => setOrganization(e.target.value)}
          />
        )}
      </Field>
      <Field label={tr('说明')} error={undefined}>
        {({ id, describedBy }) => (
          <Input
            id={id}
            size="lg"
            autoComplete="off"
            value={description}
            aria-describedby={describedBy}
            onChange={(e) => setDescription(e.target.value)}
          />
        )}
      </Field>
      <fieldset className={styles.kinds}>
        <legend className={styles.kindLegend}>{tr('密钥算法')}</legend>
        <div className={styles.kindOptions}>
          {caAlgorithms.map((a) => (
            <label key={a.id} className={styles.kind}>
              <input
                type="radio"
                name="ca-algorithm"
                value={a.id}
                checked={algorithm === a.id}
                onChange={() => setAlgorithm(a.id)}
              />
              {a.label}
            </label>
          ))}
        </div>
      </fieldset>
      <Field
        label={tr('有效期（天）')}
        hint={
          upper
            ? tr('留空为 1825 天；不超过上级 CA 的到期时间 {notAfter}', {
                notAfter: shortDate(upper.not_after),
              })
            : tr('留空为 3650 天')
        }
        error={daysError}
      >
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            inputMode="numeric"
            autoComplete="off"
            placeholder={upper ? '1825' : '3650'}
            value={days}
            invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => {
              setDays(e.target.value.trim());
              create.reset();
            }}
          />
        )}
      </Field>
    </Dialog>
  );
}
