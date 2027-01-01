import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Lock, MessageSquareText } from 'lucide-react';
import { type FormEvent, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  declineAgentInputMutation,
  fillAgentInputMutation,
  getAgentInputOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { AgentInputKey, AgentInputOutputBody } from '@/api/gen/types.gen';
import { EntryPage, ErrorBanner, entryStyles } from '@/features/entry/EntryLayout';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, EnvChip, Field, Input, Tag, Textarea } from '@/ui';
import { Heading } from './AuthorizePage';
import styles from './agents.module.css';

/**
 * The page an agent's link leads to: the user enters the values of the keys
 * it named. They go to the server and never to the agent.
 */
export function InputPage({ input }: { input: string }) {
  return (
    <EntryPage wide>
      <Request input={input} />
    </EntryPage>
  );
}

/** Codes that mean the request was answered or ran out meanwhile; reloading shows which. */
const settled = (err: unknown) =>
  err instanceof ApiError && (err.code === 'agent_input_answered' || err.code === 'agent_input_expired');

function Request({ input }: { input: string }) {
  const qc = useQueryClient();
  const options = getAgentInputOptions({ path: { input } });
  // Nothing typed may be lost to a reload of the same request.
  const { data, isPending, error } = useQuery({ ...options, retry: false, refetchOnWindowFocus: false });
  const answered = (view: AgentInputOutputBody) => qc.setQueryData(options.queryKey, view);
  const reload = (err: unknown) => {
    if (settled(err)) void qc.invalidateQueries({ queryKey: options.queryKey });
  };
  // The values leave the page with the request and are not kept for devtools or retries.
  const fill = useMutation({ ...fillAgentInputMutation(), gcTime: 0, onSuccess: answered, onError: reload });
  const decline = useMutation({ ...declineAgentInputMutation(), onSuccess: answered, onError: reload });

  if (error)
    return (
      <>
        <Heading title={tr('无法填写')} subtitle={errorMessage(error)} />
        {!(error instanceof ApiError && error.code === 'agent_input_other_user') && (
          <p className={styles.hint}>{tr('需要时让 Agent 重新请求')}</p>
        )}
      </>
    );
  if (isPending)
    return (
      <>
        <Heading title={tr('填写密钥')} />
        <p className={entryStyles.subtitle} role="status">
          {tr('正在读取填写请求')}
        </p>
      </>
    );

  switch (data.status) {
    case 'filled':
      return (
        <Heading
          title={tr('已保存')}
          subtitle={tr('回到 {agent} 继续，它只知道值已填好，此页面可以关闭', { agent: data.agent })}
        />
      );
    case 'waiting_approval':
      return (
        <>
          <Heading
            title={tr('已提交审批')}
            subtitle={tr('{environment} 是受保护的环境，审批通过后才会生效', {
              environment: data.environment,
            })}
          />
          {data.approval !== undefined && (
            <Link
              to="/o/$org/approvals/$number"
              params={{ org: data.org, number: String(data.approval) }}
              className={styles.link}
            >
              {tr('查看审批 #{number}', { number: data.approval })}
            </Link>
          )}
        </>
      );
    case 'declined':
      return (
        <Heading
          title={tr('已拒绝')}
          subtitle={tr('没有保存任何内容，{agent} 会得知', { agent: data.agent })}
        />
      );
    case 'expired':
      return <Heading title={tr('填写请求已过期')} subtitle={tr('需要时让 Agent 重新请求')} />;
  }

  const failed = [fill.error, decline.error].find((e) => e && !settled(e));
  return (
    <Form
      request={data}
      failure={failed ? errorMessage(failed) : undefined}
      saving={fill.isPending}
      declining={decline.isPending}
      onFill={(values) => fill.mutate({ path: { input }, body: { values } })}
      onDecline={() => decline.mutate({ path: { input } })}
    />
  );
}

function Form({
  request: r,
  failure,
  saving,
  declining,
  onFill,
  onDecline,
}: {
  request: AgentInputOutputBody;
  failure?: string;
  saving: boolean;
  declining: boolean;
  onFill: (values: string[]) => void;
  onDecline: () => void;
}) {
  const [values, setValues] = useState(() => r.keys.map(() => ''));
  const [checked, setChecked] = useState(false);
  const busy = saving || declining;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setChecked(true);
    if (values.every((v) => v !== '')) onFill(values);
  };

  return (
    <>
      <Heading
        title={tr('填写密钥')}
        subtitle={tr('{agent} 需要以下密钥的值。值直接存入 EnvArk，不会交给它', { agent: r.agent })}
      />
      {failure && <ErrorBanner>{failure}</ErrorBanner>}
      <dl className={entryStyles.props}>
        <dt>{tr('组织')}</dt>
        <dd>{r.org_name}</dd>
        <dt>{tr('保存到')}</dt>
        <dd className={styles.target}>
          <span className={entryStyles.mono}>{r.project}</span>
          <EnvChip name={r.environment} color={r.color ?? 'graphite'} protectedEnv={r.protected} />
        </dd>
      </dl>
      {r.note && (
        <figure className={styles.note}>
          <figcaption>
            <MessageSquareText size={13} strokeWidth={2.1} aria-hidden />
            {tr('{agent} 的说明', { agent: r.agent })}
          </figcaption>
          <blockquote>{r.note}</blockquote>
        </figure>
      )}
      <form className={entryStyles.form} onSubmit={submit} noValidate autoComplete="off">
        {r.keys.map((k, i) => (
          <ValueField
            key={`${k.folder}/${k.key}`}
            item={k}
            first={i === 0}
            value={values[i] ?? ''}
            disabled={busy}
            error={checked && values[i] === '' ? tr('请填写值') : undefined}
            onChange={(v) => setValues((all) => all.map((old, j) => (j === i ? v : old)))}
          />
        ))}
        {r.protected && (
          <p className={styles.caution}>
            <Lock size={14} strokeWidth={2.2} aria-hidden />
            <span>{tr('此环境受保护，提交后需要审批才会生效')}</span>
          </p>
        )}
        <div className={styles.actions}>
          <Button
            variant="secondary"
            size="lg"
            pending={declining}
            disabled={saving}
            onClick={onDecline}
            type="button"
          >
            {tr('拒绝填写')}
          </Button>
          <Button type="submit" variant="primary" size="lg" pending={saving} disabled={declining}>
            {r.protected ? tr('提交审批') : tr('保存')}
          </Button>
        </div>
      </form>
    </>
  );
}

/** One value, hidden as it is typed. A pasted value of several lines opens the larger field, which keeps them. */
function ValueField({
  item,
  first,
  value,
  disabled,
  error,
  onChange,
}: {
  item: AgentInputKey;
  first: boolean;
  value: string;
  disabled: boolean;
  error?: string;
  onChange: (value: string) => void;
}) {
  const [lines, setLines] = useState(item.multiline);
  const path = item.folder === '/' ? '' : `${item.folder.slice(1)}/`;
  return (
    <div className={styles.value}>
      <Field
        label={
          <span className={styles.key}>
            <span>
              {path && <span className={styles.folder}>{path}</span>}
              {item.key}
            </span>
            <Tag variant="weak">{item.exists ? tr('替换现有值') : tr('新建||new')}</Tag>
          </span>
        }
        error={error}
      >
        {({ id, describedBy, invalid }) =>
          lines ? (
            <Textarea
              id={id}
              mono
              rows={6}
              autoFocus={first || !item.multiline}
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              disabled={disabled}
              value={value}
              onChange={(e) => onChange(e.target.value)}
            />
          ) : (
            <Input
              id={id}
              type="password"
              size="lg"
              mono
              autoFocus={first}
              // Browsers ignore "off" for passwords and would offer the user's own.
              autoComplete="new-password"
              data-1p-ignore
              data-lpignore="true"
              aria-describedby={describedBy}
              invalid={invalid}
              disabled={disabled}
              value={value}
              onChange={(e) => onChange(e.target.value)}
              onPaste={(e) => {
                const pasted = e.clipboardData.getData('text').replace(/\r\n?/g, '\n');
                if (!pasted.replace(/\n$/, '').includes('\n')) return;
                e.preventDefault();
                const { selectionStart, selectionEnd } = e.currentTarget;
                onChange(
                  value.slice(0, selectionStart ?? value.length) +
                    pasted +
                    value.slice(selectionEnd ?? value.length),
                );
                setLines(true);
              }}
            />
          )
        }
      </Field>
      {!lines && (
        <button type="button" className={styles.more} disabled={disabled} onClick={() => setLines(true)}>
          {tr('多行输入')}
        </button>
      )}
    </div>
  );
}
