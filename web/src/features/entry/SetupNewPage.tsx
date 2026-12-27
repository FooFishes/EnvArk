import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { Check, Download, FileKey } from 'lucide-react';
import { type FormEvent, useEffect, useId, useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  completeSetupMutation,
  createRecoveryKitMutation,
  getMetaQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { optionalEmail } from '@/lib/email';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { EMPTY } from '@/lib/format';
import { BlurText, Button, Field, Input, layout, Tag, useToast } from '@/ui';
import { downloadText } from './download';
import { EntryPage, ErrorBanner, Stepper, entryStyles as styles, useStep } from './EntryLayout';

const STEPS = [tr('管理员账号'), tr('第一个组织'), tr('急救恢复卡')];
const LAST = STEPS.length - 1;
const MIN_PASSWORD = 10;

const schema = z.object({
  username: z
    .string()
    .trim()
    .min(1, tr('账号不能为空'))
    .regex(/^[A-Za-z0-9._-]+$/, messageFor('invalid_username')),
  password: z.string().min(MIN_PASSWORD, messageFor('password_too_short')),
  email: optionalEmail(),
  orgName: z.string().trim().min(1, tr('组织名称不能为空')),
});

type Name = keyof z.input<typeof schema>;

/** The step that holds each field, and where the server reports its errors. */
const FIELDS: { name: Name; step: number; location: string }[] = [
  { name: 'username', step: 0, location: 'body.admin.username' },
  { name: 'password', step: 0, location: 'body.admin.password' },
  { name: 'email', step: 0, location: 'body.admin.email' },
  { name: 'orgName', step: 1, location: 'body.org_name' },
];

const STEP_FIELDS: Name[][] = [['username', 'password', 'email'], ['orgName']];

function isFieldError(err: unknown): boolean {
  return err instanceof ApiError && err.fields.some((f) => FIELDS.some((x) => x.location === f.location));
}

/** First run, new instance: the administrator, the first organization, then the recovery kit. */
export function SetupNewPage() {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const titleId = useId();
  const hintId = useId();
  const [step, setStep] = useStep();
  const [downloaded, setDownloaded] = useState(false);
  const form = useForm({
    resolver: zodResolver(schema),
    defaultValues: { username: '', password: '', email: '', orgName: '' },
  });
  const {
    register,
    setFocus,
    formState: { errors },
  } = form;

  useEffect(() => {
    const name = STEP_FIELDS[step]?.[0];
    if (name) setFocus(name);
  }, [step, setFocus]);

  /** Setup was finished elsewhere meanwhile; this page cannot open again. */
  const leave = () => {
    qc.removeQueries({ queryKey: getMetaQueryKey() });
    void navigate({ to: '/' });
  };

  const kit = useMutation({
    ...createRecoveryKitMutation(),
    onMutate: () => setDownloaded(false),
    onError: (err) => {
      if (err instanceof ApiError && err.code === 'already_initialized') leave();
    },
  });

  const setup = useMutation({
    ...completeSetupMutation(),
    onSuccess: async () => {
      qc.removeQueries({ queryKey: getMetaQueryKey() });
      toast(tr('已完成初始化'));
      await navigate({ to: '/login' });
    },
    onError: (err) => {
      if (!(err instanceof ApiError)) return;
      if (err.code === 'already_initialized') return leave();
      // The kit is kept for one hour; a new one must be downloaded again.
      if (err.code === 'setup_expired') return void kit.mutate({});
      let back: number | undefined;
      for (const f of FIELDS) {
        const message = fieldMessage(err, f.location);
        if (!message) continue;
        form.setError(f.name, { message });
        back = Math.min(back ?? f.step, f.step);
      }
      if (back !== undefined) setStep(back);
    },
  });

  const next = async () => {
    if (!(await form.trigger(STEP_FIELDS[step]))) return;
    if (step + 1 === LAST && !kit.data && !kit.isPending) kit.mutate({});
    setStep(step + 1);
  };

  const finish = form.handleSubmit((v) => {
    if (!kit.data || !downloaded) return;
    setup.mutate({
      body: {
        setup_id: kit.data.setup_id,
        admin: { username: v.username, password: v.password, ...(v.email && { email: v.email }) },
        org_name: v.orgName,
      },
    });
  });

  const onSubmit = (e: FormEvent<HTMLFormElement>) => {
    if (step === LAST) return void finish(e);
    e.preventDefault();
    void next();
  };

  const back = () => {
    if (step === 0) void navigate({ to: '/setup' });
    else setStep(step - 1);
  };

  const download = () => {
    if (!kit.data) return;
    downloadText(kit.data.file_name, kit.data.content);
    setDownloaded(true);
  };

  const formError = setup.isError && !isFieldError(setup.error) ? errorMessage(setup.error) : undefined;
  const missing = step === LAST && !downloaded;
  const values = form.getValues();

  return (
    <EntryPage wide>
      <h1 className={styles.title}>{tr('新建实例')}</h1>
      <Stepper label={tr('初始化步骤')} steps={STEPS} current={step} />
      <form className={styles.flow} onSubmit={onSubmit} noValidate>
        <section className={styles.section} aria-labelledby={titleId}>
          {step === 0 && (
            <>
              <h2 id={titleId} className={styles.sectionTitle}>
                {tr('设置管理员账号')}
              </h2>
              <Field
                label={tr('账号||login')}
                hint={messageFor('invalid_username')}
                error={errors.username?.message}
              >
                {({ id, describedBy, invalid }) => (
                  <Input
                    id={id}
                    size="lg"
                    autoComplete="username"
                    autoCapitalize="off"
                    spellCheck={false}
                    aria-describedby={describedBy}
                    invalid={invalid}
                    {...register('username')}
                  />
                )}
              </Field>
              <Field
                label={tr('密码')}
                hint={tr('至少 {min} 位', { min: MIN_PASSWORD })}
                error={errors.password?.message}
              >
                {({ id, describedBy, invalid }) => (
                  <Input
                    id={id}
                    size="lg"
                    type="password"
                    autoComplete="new-password"
                    aria-describedby={describedBy}
                    invalid={invalid}
                    {...register('password')}
                  />
                )}
              </Field>
              <Field label={tr('邮箱')} hint={tr('选填')} error={errors.email?.message}>
                {({ id, describedBy, invalid }) => (
                  <Input
                    id={id}
                    size="lg"
                    type="email"
                    autoComplete="email"
                    spellCheck={false}
                    aria-describedby={describedBy}
                    invalid={invalid}
                    {...register('email')}
                  />
                )}
              </Field>
            </>
          )}
          {step === 1 && (
            <>
              <h2 id={titleId} className={styles.sectionTitle}>
                {tr('创建第一个组织')}
              </h2>
              <Field label={tr('组织名称')} error={errors.orgName?.message}>
                {({ id, describedBy, invalid }) => (
                  <Input
                    id={id}
                    size="lg"
                    autoComplete="organization"
                    aria-describedby={describedBy}
                    invalid={invalid}
                    {...register('orgName')}
                  />
                )}
              </Field>
            </>
          )}
          {step === LAST && (
            <>
              <h2 id={titleId} className={styles.sectionTitle}>
                {tr('下载急救恢复卡')}
              </h2>
              {formError && <ErrorBanner>{formError}</ErrorBanner>}
              {kit.isError && <ErrorBanner>{errorMessage(kit.error)}</ErrorBanner>}
              <div className={styles.kit}>
                <span className={styles.kitIcon} aria-hidden>
                  <FileKey size={20} strokeWidth={1.8} />
                </span>
                <dl className={styles.kitProps}>
                  <dt>{tr('内容')}</dt>
                  <dd>{tr('根密钥恢复码、实例指纹')}</dd>
                  <dt>{tr('实例指纹')}</dt>
                  <dd className={styles.mono}>{kit.data?.fingerprint ?? EMPTY}</dd>
                  <dt>{tr('状态')}</dt>
                  <dd>
                    {downloaded ? (
                      <Tag icon={<Check size={12} strokeWidth={2.8} aria-hidden />}>{tr('已下载')}</Tag>
                    ) : (
                      <Tag variant="quiet">{tr('未下载')}</Tag>
                    )}
                  </dd>
                </dl>
                {kit.isError ? (
                  <Button variant="secondary" size="lg" onClick={() => kit.mutate({})}>
                    {tr('重新生成')}
                  </Button>
                ) : (
                  <Button
                    variant={downloaded ? 'secondary' : 'primary'}
                    size="lg"
                    icon={<Download size={15} strokeWidth={2.2} aria-hidden />}
                    pending={kit.isPending}
                    disabled={!kit.data}
                    onClick={download}
                  >
                    {tr('下载急救恢复卡')}
                  </Button>
                )}
              </div>
              <dl className={styles.props}>
                <dt>{tr('实例管理员')}</dt>
                <dd className={styles.mono}>{values.username.trim()}</dd>
                <dt>{tr('邮箱')}</dt>
                <dd>{values.email.trim() || EMPTY}</dd>
                <dt>{tr('第一个组织')}</dt>
                <dd>{values.orgName.trim()}</dd>
              </dl>
            </>
          )}
        </section>
        <div className={styles.footer}>
          <Button size="lg" onClick={back}>
            {tr('上一步')}
          </Button>
          <span className={layout.spacer} />
          {missing && (
            <span id={hintId} className={styles.footerHint}>
              {tr('需先下载急救恢复卡')}
            </span>
          )}
          <Button
            type="submit"
            variant="primary"
            size="lg"
            pending={setup.isPending}
            disabled={missing || (step === LAST && !kit.data)}
            aria-describedby={missing ? hintId : undefined}
          >
            <BlurText>{step === LAST ? tr('完成') : tr('下一步')}</BlurText>
          </Button>
        </div>
      </form>
    </EntryPage>
  );
}
