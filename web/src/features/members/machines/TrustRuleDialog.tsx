import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useId } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { createTrustRuleMutation, updateTrustRuleMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { TrustRule, UpdateTrustRuleInputBody } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, fieldStyles, Input, layout, Tag, useToast } from '@/ui';
import { invalidateMembers } from '../access';
import { Picker } from '../Picker';
import { machineError, machineFieldError } from './errors';
import { IssuerName } from './IssuerName';
import { DEFAULT_AUDIENCE, GITHUB_ISSUER, splitList } from './labels';
import styles from './Machines.module.css';
import { MAX_BRANCHES, NAME_RULE, nameSchema, normalizeIssuer, validBranch, validRepository } from './rules';

const schema = z
  .object({
    name: nameSchema,
    provider: z.enum(['github', 'custom']),
    issuer: z.string(),
    audience: z
      .string()
      .trim()
      .refine((v) => v !== '' && !/\s/.test(v), tr('受众不能为空，也不能包含空格')),
    repository: z
      .string()
      .trim()
      .refine((v) => v !== '', tr('仓库不能为空'))
      .refine(validRepository, tr('格式为 owner/repo')),
    branches: z.string().superRefine((v, ctx) => {
      const list = splitList(v);
      const bad = list.find((b) => !validBranch(b));
      if (list.length === 0) ctx.addIssue({ code: 'custom', message: tr('至少填写一个分支') });
      else if (bad)
        ctx.addIssue({ code: 'custom', message: tr('{bad} 不是有效的分支名，只有末尾可以使用 *', { bad }) });
      else if (new Set(list).size > MAX_BRANCHES)
        ctx.addIssue({ code: 'custom', message: tr('最多 20 个分支') });
    }),
    environment: z.string(),
  })
  .refine((v) => v.provider === 'github' || normalizeIssuer(v.issuer) !== null, {
    path: ['issuer'],
    message: tr('Issuer 须为 https 地址'),
  });

type FormValues = z.input<typeof schema>;

function valuesOf(rule?: TrustRule): FormValues {
  if (!rule) {
    return {
      name: '',
      provider: 'github',
      issuer: GITHUB_ISSUER,
      audience: DEFAULT_AUDIENCE,
      repository: '',
      branches: 'main',
      environment: '',
    };
  }
  return {
    name: rule.name,
    provider: rule.provider,
    issuer: rule.issuer,
    audience: rule.audience,
    repository: rule.repository,
    branches: rule.branches.join(', '),
    environment: rule.environment,
  };
}

/**
 * 添加信任规则, or 编辑 one: which pipelines may exchange their OIDC token
 * for an access token, by issuer, audience, repository, branch and environment.
 * Render it only while open so it starts from the rule's current values.
 */
export function TrustRuleDialog({
  org,
  rule,
  open,
  onOpenChange,
}: {
  org: string;
  /** The rule to edit; omitted to add one. */
  rule?: TrustRule;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const issuerLabel = useId();
  const form = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: valuesOf(rule) });
  const provider = form.watch('provider');

  const done = (name: string, verb: string) => {
    void invalidateMembers(qc);
    close();
    toast(`${verb} ${name}`);
  };
  const create = useMutation({
    ...createTrustRuleMutation(),
    onSuccess: (r) => done(r.name, tr('已添加信任规则')),
  });
  const update = useMutation({ ...updateTrustRuleMutation(), onSuccess: (r) => done(r.name, tr('已保存')) });
  const save = rule ? update : create;
  const version = useAtOpen(open, rule?.version);

  function close() {
    onOpenChange(false);
    form.reset(valuesOf(rule));
    create.reset();
    update.reset();
  }

  const submit = form.handleSubmit((v) => {
    const next = {
      name: v.name.trim(),
      issuer: v.provider === 'github' ? GITHUB_ISSUER : (normalizeIssuer(v.issuer) ?? v.issuer.trim()),
      audience: v.audience.trim(),
      repository: v.repository.trim(),
      branches: [...new Set(splitList(v.branches))],
      environment: v.environment.trim(),
    };
    if (!rule) {
      create.mutate({ path: { org }, body: next });
      return;
    }
    const body: UpdateTrustRuleInputBody = {};
    if (next.name !== rule.name) body.name = next.name;
    if (next.issuer !== rule.issuer) body.issuer = next.issuer;
    if (next.audience !== rule.audience) body.audience = next.audience;
    if (next.repository !== rule.repository) body.repository = next.repository;
    if (next.branches.join() !== rule.branches.join()) body.branches = next.branches;
    if (next.environment !== rule.environment) body.environment = next.environment;
    if (Object.keys(body).length === 0) {
      close();
      return;
    }
    update.mutate({ path: { org, rule: rule.id }, body: { ...body, version } });
  });

  const err = save.error;
  const errors = form.formState.errors;
  const fieldError = (name: keyof FormValues, location: string) =>
    errors[name]?.message ?? machineFieldError(err, location);
  const nameError = fieldError('name', 'body.name');
  const issuerError = fieldError('issuer', 'body.issuer');
  const audienceError = fieldError('audience', 'body.audience');
  const repositoryError = fieldError('repository', 'body.repository');
  const branchesError = fieldError('branches', 'body.branches');
  const environmentError = fieldError('environment', 'body.environment');
  const underFields =
    nameError || issuerError || audienceError || repositoryError || branchesError || environmentError;
  const formError = err && !underFields ? machineError(err) : undefined;
  const reset = () => save.reset();

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={rule ? tr('编辑信任规则') : tr('添加信任规则')}
      meta={<Tag variant="quiet">OIDC</Tag>}
      width={560}
      onSubmit={() => void submit()}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={save.isPending}>
            {rule ? tr('保存') : tr('添加')}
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
            placeholder="gha-payment-api"
            aria-describedby={describedBy}
            invalid={invalid}
            {...form.register('name', { onChange: reset })}
          />
        )}
      </Field>
      <div className={styles.pair}>
        <div className={fieldStyles.field}>
          <span id={issuerLabel} className={fieldStyles.label}>
            {tr('签发方')}
          </span>
          <Picker
            value={provider}
            aria-labelledby={issuerLabel}
            placeholder={tr('选择签发方')}
            options={[
              { value: 'github', label: <IssuerName provider="github" /> },
              { value: 'custom', label: <IssuerName provider="custom" /> },
            ]}
            onChange={(v) => {
              reset();
              const github = v === 'github';
              form.setValue('provider', github ? 'github' : 'custom');
              form.setValue('issuer', github ? GITHUB_ISSUER : '');
              form.clearErrors('issuer');
            }}
          />
        </div>
        <Field label={tr('受众')} hint={tr('流水线申请 OIDC 令牌时填写的 audience')} error={audienceError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('audience', { onChange: reset })}
            />
          )}
        </Field>
      </div>
      <Field
        label="Issuer"
        hint={provider === 'github' ? undefined : tr('https 地址，与令牌的 iss 一致')}
        error={issuerError}
      >
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoComplete="off"
            readOnly={provider === 'github'}
            className={provider === 'github' ? styles.readonly : undefined}
            placeholder="https://gitlab.example.com"
            aria-describedby={describedBy}
            invalid={invalid}
            {...form.register('issuer', { onChange: reset })}
          />
        )}
      </Field>
      <Field label={tr('仓库')} hint={tr('格式为 owner/repo')} error={repositoryError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoComplete="off"
            placeholder="acme/payment-api"
            aria-describedby={describedBy}
            invalid={invalid}
            {...form.register('repository', { onChange: reset })}
          />
        )}
      </Field>
      <div className={styles.pair}>
        <Field
          label={tr('分支')}
          hint={tr('多个分支用逗号分隔；末尾 * 匹配同一前缀的分支')}
          error={branchesError}
        >
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoComplete="off"
              placeholder="main, release/*"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('branches', { onChange: reset })}
            />
          )}
        </Field>
        <Field label={tr('环境')} hint={tr('留空时不检查环境')} error={environmentError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoComplete="off"
              placeholder="production"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('environment', { onChange: reset })}
            />
          )}
        </Field>
      </div>
    </Dialog>
  );
}
