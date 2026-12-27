import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useEffect, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  createCertTemplateMutation,
  getCaQueryKey,
  listCasQueryKey,
  listProjectsOptions,
  updateCertTemplateMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Template } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, NativeSelect, Textarea, useToast } from '@/ui';
import styles from './Certs.module.css';
import { type Usage, usages } from './labels';

const namePattern = /^[a-z0-9][a-z0-9-]{0,62}$/;
const lines = (text: string) =>
  text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean);

/** The first field error of a list field, with the line it is on: 第 2 行：域名格式不正确. */
function listError(error: unknown, field: string): string | undefined {
  if (!(error instanceof ApiError)) return undefined;
  for (const f of error.fields) {
    if (f.location === `body.${field}`) return messageFor(f.code);
    const m = f.location.match(new RegExp(`^body\\.${field}\\[(\\d+)\\]$`));
    if (m) return tr('第 {line} 行：{message}', { line: Number(m[1]) + 1, message: messageFor(f.code) });
  }
  return undefined;
}

/** 新建签发模板 on an intermediate CA, or 编辑签发模板 for an existing one. */
export function TemplateDialog({
  org,
  ca,
  template,
  open,
  onOpenChange,
}: {
  org: string;
  ca: string;
  /** The template to edit; absent creates one. */
  template?: Template;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const projectId = useId();
  const { data: projects } = useQuery({
    ...listProjectsOptions({ path: { org } }),
    enabled: open && !template,
  });
  const [project, setProject] = useState('');
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [domains, setDomains] = useState('');
  const [ranges, setRanges] = useState('');
  const [usage, setUsage] = useState<Usage>('server');
  const [days, setDays] = useState('90');
  const [submitted, setSubmitted] = useState(false);
  const create = useMutation(createCertTemplateMutation());
  const update = useMutation(updateCertTemplateMutation());
  const m = template ? update : create;
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, template);
  const version = loaded?.version;
  const projectNames = projects?.projects.map((p) => p.name) ?? [];

  useEffect(() => {
    if (!open) return;
    setProject(loaded?.project ?? '');
    setName(loaded?.name ?? '');
    setDescription(loaded?.description ?? '');
    setDomains(loaded?.domains.join('\n') ?? '');
    setRanges(loaded?.ip_ranges.join('\n') ?? '');
    setUsage((loaded?.usage as Usage | undefined) ?? 'server');
    setDays(String(loaded?.max_days ?? 90));
    setSubmitted(false);
    create.reset();
    update.reset();
  }, [open, loaded, create.reset, update.reset]);

  useEffect(() => {
    if (open && !template && !project && projectNames[0]) setProject(projectNames[0]);
  }, [open, template, project, projectNames]);

  const fieldCode = (location: string) =>
    m.error instanceof ApiError ? m.error.fields.find((f) => f.location === location)?.code : undefined;
  const daysValid = Number.isInteger(Number(days)) && Number(days) >= 1 && Number(days) <= 3650;
  const nameError =
    !template && submitted && !namePattern.test(name.trim())
      ? messageFor('invalid_ca_name')
      : fieldCode('body.name') && messageFor(fieldCode('body.name') ?? '');
  const empty = submitted && lines(domains).length === 0 && lines(ranges).length === 0;
  const domainsError = empty ? messageFor('template_without_names') : listError(m.error, 'domains');
  const rangesError = listError(m.error, 'ip_ranges');
  const daysError = submitted && !daysValid ? messageFor('invalid_validity') : listError(m.error, 'max_days');
  const formError =
    m.isError && !(m.error instanceof ApiError && m.error.fields.length > 0)
      ? errorMessage(m.error)
      : undefined;

  const done = (message: string) => {
    void qc.invalidateQueries({ queryKey: getCaQueryKey({ path: { org, ca } }) });
    void qc.invalidateQueries({ queryKey: listCasQueryKey({ path: { org } }) });
    toast(message);
    onOpenChange(false);
  };

  const submit = () => {
    setSubmitted(true);
    create.reset();
    update.reset();
    if ((!template && !namePattern.test(name.trim())) || !daysValid) return;
    if (lines(domains).length === 0 && lines(ranges).length === 0) return;
    const fields = {
      description: description.trim() || undefined,
      domains: lines(domains),
      ip_ranges: lines(ranges),
      usage,
      max_days: Number(days),
    };
    if (template) {
      update.mutate(
        { path: { org, project: template.project, template: template.name }, body: { ...fields, version } },
        { onSuccess: (t) => done(tr('已保存签发模板 {name}', { name: t.name })) },
      );
    } else {
      create.mutate(
        { path: { org, ca }, body: { ...fields, project, name: name.trim() } },
        { onSuccess: (t) => done(tr('已新建签发模板 {name}', { name: t.name })) },
      );
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={template ? tr('编辑签发模板 {name}', { name: template.name }) : tr('新建签发模板')}
      width={560}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" pending={m.isPending}>
            {template ? tr('保存') : tr('新建')}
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
      {!template && (
        <>
          <div className={styles.fieldRow}>
            <label className={styles.label} htmlFor={projectId}>
              {tr('项目')}
            </label>
            <NativeSelect id={projectId} value={project} onChange={(e) => setProject(e.target.value)}>
              {projectNames.map((p) => (
                <option key={p} value={p}>
                  {p}
                </option>
              ))}
            </NativeSelect>
          </div>
          <Field
            label={tr('名称')}
            hint={tr('小写字母、数字与连字符（-），例如 mtls')}
            error={nameError || undefined}
          >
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
        </>
      )}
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
      <Field
        label={tr('允许的域名')}
        hint={tr('每行一个；*.svc.internal 允许 svc.internal 下的全部名称')}
        error={domainsError}
      >
        {({ id, describedBy, invalid }) => (
          <Textarea
            id={id}
            mono
            rows={3}
            value={domains}
            invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => setDomains(e.target.value)}
          />
        )}
      </Field>
      <Field label={tr('允许的 IP 段')} hint={tr('每行一个，例如 10.0.0.0/16')} error={rangesError}>
        {({ id, describedBy, invalid }) => (
          <Textarea
            id={id}
            mono
            rows={2}
            value={ranges}
            invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => setRanges(e.target.value)}
          />
        )}
      </Field>
      <fieldset className={styles.kinds}>
        <legend className={styles.kindLegend}>{tr('密钥用途')}</legend>
        <div className={styles.kindOptions}>
          {usages.map((u) => (
            <label key={u.id} className={styles.kind}>
              <input
                type="radio"
                name="template-usage"
                value={u.id}
                checked={usage === u.id}
                onChange={() => setUsage(u.id)}
              />
              {u.label}
            </label>
          ))}
        </div>
      </fieldset>
      <Field label={tr('最长有效期（天）')} error={daysError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            inputMode="numeric"
            autoComplete="off"
            value={days}
            invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => setDays(e.target.value.trim())}
          />
        )}
      </Field>
    </Dialog>
  );
}
