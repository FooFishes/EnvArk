import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Download, EyeOff, MessageSquareText } from 'lucide-react';
import { type FormEvent, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  confirmAgentActionMutation,
  declineAgentActionMutation,
  getAgentActionOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { AgentActionOutputBody, AgentActionResult, AgentActionSecret } from '@/api/gen/types.gen';
import { readBase64 } from '@/features/certs/UploadFields';
import { EntryPage, ErrorBanner, entryStyles } from '@/features/entry/EntryLayout';
import { useReauth } from '@/features/project/Reauth';
import { saveFile } from '@/features/project/SecretValue';
import { gatewayCommand } from '@/features/sync/GatewayDialogs';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, CopyButton, copyText, DropZone, Field, Input, Tag } from '@/ui';
import { Heading } from './AuthorizePage';
import { destructive, fieldLabel, fieldValue, operationLabels } from './actionLabels';
import styles from './agents.module.css';

/**
 * The page an agent's link leads to when it prepared something the user has
 * to decide: exactly what would happen, the secrets it takes, and after
 * confirming the secrets it gave. The agent sees none of them.
 */
export function ConfirmPage({ action }: { action: string }) {
  return (
    <EntryPage wide>
      <Request action={action} />
    </EntryPage>
  );
}

/** Codes that mean the request was answered or ran out meanwhile; reloading shows which. */
const settled = (err: unknown) =>
  err instanceof ApiError && (err.code === 'agent_input_answered' || err.code === 'agent_input_expired');

function Request({ action }: { action: string }) {
  const qc = useQueryClient();
  const path = { action };
  const options = getAgentActionOptions({ path });
  // Nothing typed may be lost to a reload of the same request.
  const { data, isPending, error } = useQuery({ ...options, retry: false, refetchOnWindowFocus: false });
  const reload = (err: unknown) => {
    if (settled(err)) void qc.invalidateQueries({ queryKey: options.queryKey });
  };
  // Secrets, typed or returned, stay with this page and out of the cache.
  const confirm = useMutation({ ...confirmAgentActionMutation(), gcTime: 0, onError: reload });
  const decline = useMutation({
    ...declineAgentActionMutation(),
    onSuccess: (view) => qc.setQueryData(options.queryKey, view),
    onError: reload,
  });
  const { guard, dialog } = useReauth();
  const [failure, setFailure] = useState<string>();

  if (error)
    return (
      <>
        <Heading title={tr('无法确认')} subtitle={errorMessage(error)} />
        {!(error instanceof ApiError && error.code === 'agent_input_other_user') && (
          <p className={styles.hint}>{tr('仍需要时，让 Agent 重新发起')}</p>
        )}
      </>
    );
  if (isPending)
    return (
      <>
        <Heading title={tr('确认操作')} />
        <p className={entryStyles.subtitle} role="status">
          {tr('正在读取请求')}
        </p>
      </>
    );

  const view = confirm.data ?? data;
  const title = operationLabels[view.operation];
  switch (view.status) {
    case 'done':
      return <Done view={view} title={title} />;
    case 'waiting_approval':
      return (
        <>
          <Heading title={tr('已提交审批')} subtitle={tr('受保护的内容，审批通过后才会生效')} />
          {view.approval !== undefined && (
            <Link
              to="/o/$org/approvals/$number"
              params={{ org: view.org, number: String(view.approval) }}
              className={styles.link}
            >
              {tr('查看审批 #{number}', { number: view.approval })}
            </Link>
          )}
        </>
      );
    case 'declined':
      return (
        <Heading
          title={tr('已拒绝')}
          subtitle={tr('没有执行任何操作，{agent} 会得知', { agent: view.agent })}
        />
      );
    case 'expired':
      return <Heading title={tr('请求已过期')} subtitle={tr('仍需要时，让 Agent 重新发起')} />;
  }

  const run = async (secrets: Record<string, string>) => {
    setFailure(undefined);
    try {
      await guard(title, async () => {
        await confirm.mutateAsync({ path, body: { secrets } });
      });
    } catch (err) {
      if (!settled(err)) setFailure(errorMessage(err));
    }
  };
  const refused = decline.error && !settled(decline.error) ? errorMessage(decline.error) : undefined;
  return (
    <>
      <Form
        request={view}
        title={title}
        failure={failure ?? refused}
        running={confirm.isPending}
        declining={decline.isPending}
        onConfirm={(secrets) => void run(secrets)}
        onDecline={() => decline.mutate({ path })}
      />
      {dialog}
    </>
  );
}

function Form({
  request: r,
  title,
  failure,
  running,
  declining,
  onConfirm,
  onDecline,
}: {
  request: AgentActionOutputBody;
  title: string;
  failure?: string;
  running: boolean;
  declining: boolean;
  onConfirm: (secrets: Record<string, string>) => void;
  onDecline: () => void;
}) {
  const [secrets, setSecrets] = useState<Record<string, string>>({});
  const [checked, setChecked] = useState(false);
  const busy = running || declining;
  const label = (name: string) => fieldLabel(r.operation, name);
  // The server puts the agent's name in front of what it noted.
  const note = r.fields.find((f) => f.name === 'note')?.values[0]?.replace(`${r.agent}: `, '');

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setChecked(true);
    if (r.secrets.some((s) => s.required && !secrets[s.name])) return;
    onConfirm(Object.fromEntries(Object.entries(secrets).filter(([, v]) => v !== '')));
  };

  return (
    <>
      <Heading title={title} subtitle={tr('{agent} 准备了以下操作，确认后才会执行', { agent: r.agent })} />
      {failure && <ErrorBanner>{failure}</ErrorBanner>}
      <dl className={entryStyles.props}>
        <dt>{tr('组织')}</dt>
        <dd>{r.org_name}</dd>
        {r.fields
          .filter((f) => f.name !== 'note')
          .map((f) => (
            <FieldRow key={f.name} label={label(f.name)} values={fieldValue(f)} />
          ))}
      </dl>
      {note && note !== r.agent && (
        <figure className={styles.note}>
          <figcaption>
            <MessageSquareText size={13} strokeWidth={2.1} aria-hidden />
            {tr('{agent} 的说明', { agent: r.agent })}
          </figcaption>
          <blockquote>{note}</blockquote>
        </figure>
      )}
      <form className={entryStyles.form} onSubmit={submit} noValidate autoComplete="off">
        {r.secrets.map((s) => (
          <SecretField
            key={s.name}
            secret={s}
            label={label(s.name)}
            value={secrets[s.name] ?? ''}
            disabled={busy}
            error={checked && s.required && !secrets[s.name] ? tr('请填写') : undefined}
            onChange={(v) => setSecrets((all) => ({ ...all, [s.name]: v }))}
          />
        ))}
        {(r.secrets.length > 0 || r.hides) && (
          <p className={styles.private}>
            <EyeOff size={14} strokeWidth={2.1} aria-hidden />
            <span>
              {r.hides
                ? tr('结果里的机密只在此页面显示，不会交给 {agent}', { agent: r.agent })
                : tr('填写的内容不会交给 {agent}', { agent: r.agent })}
            </span>
          </p>
        )}
        <div className={styles.actions}>
          <Button
            variant="secondary"
            size="lg"
            pending={declining}
            disabled={running}
            onClick={onDecline}
            type="button"
          >
            {tr('拒绝')}
          </Button>
          <Button
            type="submit"
            variant={destructive(r.operation) ? 'danger' : 'primary'}
            size="lg"
            pending={running}
            disabled={declining}
          >
            {title}
          </Button>
        </div>
      </form>
    </>
  );
}

function FieldRow({ label, values }: { label: string; values: string[] }) {
  return (
    <>
      <dt>{label}</dt>
      <dd className={entryStyles.mono}>
        {values.length === 1 ? (
          values[0]
        ) : (
          <ul className={styles.values}>
            {values.map((v) => (
              <li key={v}>{v}</li>
            ))}
          </ul>
        )}
      </dd>
    </>
  );
}

function SecretField({
  secret: s,
  label,
  value,
  disabled,
  error,
  onChange,
}: {
  secret: AgentActionSecret;
  label: string;
  value: string;
  disabled: boolean;
  error?: string;
  onChange: (value: string) => void;
}) {
  const [file, setFile] = useState<string>();
  return (
    <Field
      label={
        <span className={styles.secret}>
          {label}
          {s.for && <span className={styles.folder}>{s.for}</span>}
          {!s.required && <Tag variant="weak">{tr('选填')}</Tag>}
        </span>
      }
      error={error}
    >
      {({ id, describedBy, invalid }) =>
        s.kind === 'file' ? (
          <DropZone
            id={id}
            describedBy={describedBy}
            slim
            file={file ? { name: file } : null}
            onFile={async (f) => {
              onChange(await readBase64(f));
              setFile(f.name);
            }}
          />
        ) : (
          <Input
            id={id}
            type="password"
            size="lg"
            mono
            // Browsers ignore "off" for passwords and would offer the user's own.
            autoComplete="new-password"
            data-1p-ignore
            data-lpignore="true"
            aria-describedby={describedBy}
            invalid={invalid}
            disabled={disabled}
            value={value}
            onChange={(e) => onChange(e.target.value)}
          />
        )
      }
    </Field>
  );
}

/** Base64 as the text it stands for, or as it is when that is no text. */
function decoded(base64: string): string {
  try {
    const bytes = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    return base64;
  }
}

/** What the user reads or copies, in the form they need it: links and the gateway's command are made of a token. */
function shownResults(view: AgentActionOutputBody): AgentActionResult[] {
  const all = view.results ?? [];
  const origin = window.location.origin;
  const server = all.find((r) => r.name === 'server')?.value;
  return all
    .filter((r) => r.name !== 'server')
    .map((r) => {
      switch (view.operation) {
        case 'kmsDecrypt':
          return { ...r, value: decoded(r.value) };
        case 'shareSecret':
          return { ...r, value: `${origin}/share/${r.value}` };
        case 'createInvitation':
        case 'resendInvitation':
          return { ...r, value: `${origin}/invite/${r.value}` };
        case 'createGateway':
        case 'reregisterGateway':
          return { ...r, name: 'command', value: gatewayCommand(server, r.value) };
      }
      return r;
    });
}

function Done({ view, title }: { view: AgentActionOutputBody; title: string }) {
  const results = shownResults(view);
  return (
    <>
      <Heading
        title={tr('已完成')}
        subtitle={
          results.length > 0
            ? tr('{operation}：以下内容只显示一次，{agent} 看不到其中的机密', {
                operation: title,
                agent: view.agent,
              })
            : tr('{operation}，回到 {agent} 继续，此页面可以关闭', { operation: title, agent: view.agent })
        }
      />
      {results.map((r) => (
        <Result key={r.name} result={r} label={fieldLabel(view.operation, r.name)} />
      ))}
    </>
  );
}

function Result({ result: r, label }: { result: AgentActionResult; label: string }) {
  return (
    <div className={styles.result}>
      <div className={styles.blockHead}>
        <span className={styles.label}>{label}</span>
        {r.file_name ? (
          <Button
            size="sm"
            variant="secondary"
            icon={<Download size={13} strokeWidth={2.2} aria-hidden />}
            onClick={() => saveFile(r.value, r.file_name ?? '')}
          >
            {tr('下载')}
          </Button>
        ) : (
          <CopyButton size="sm" variant="secondary" onCopy={() => copyText(r.value)} />
        )}
      </div>
      <pre className={styles.output}>{r.file_name ?? r.value}</pre>
    </div>
  );
}
