import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { Check, X } from 'lucide-react';
import { type ReactNode, useEffect, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  approveRequestMutation,
  getApprovalRequestOptions,
  getApprovalRequestQueryKey,
  readApprovalValuesMutation,
  rejectRequestMutation,
  withdrawRequestMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { ApprovalItemValues, ApprovalRequestDetail, ApprovalValue } from '@/api/gen/types.gen';
import { Dots } from '@/features/project/bits';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { bytes, dateTime, EMPTY, keyPath } from '@/lib/format';
import {
  Button,
  ConfirmDialog,
  Field,
  layout,
  REVEAL_FOR,
  RevealButton,
  Tag,
  Textarea,
  useToast,
} from '@/ui';
import styles from './Approvals.module.css';
import { invalidateApprovals, POLL_MS } from './access';
import { failureLabel, kindLabels, opLabels, statusLabels, targetLabel } from './labels';

type Open = 'approve' | 'reject' | 'withdraw' | null;

/** One approval request: what it changes, who asked, and how it was decided. */
export function RequestDetail({ org, number }: { org: string; number: number }) {
  const qc = useQueryClient();
  const toast = useToast();
  const path = { org, number };
  const { data: r } = useSuspenseQuery({
    ...getApprovalRequestOptions({ path }),
    refetchInterval: (q) => (q.state.data?.status === 'pending' ? POLL_MS : false),
  });
  const [open, setOpen] = useState<Open>(null);
  const [reason, setReason] = useState('');
  const close = () => setOpen(null);

  const done = (next: ApprovalRequestDetail, message: string) => {
    qc.setQueryData(getApprovalRequestQueryKey({ path }), next);
    void invalidateApprovals(qc, org);
    close();
    toast(message);
  };
  const approve = useMutation({
    ...approveRequestMutation(),
    onSuccess: (next) =>
      done(
        next,
        next.status === 'failed'
          ? tr('#{number} 无法执行：{failure}', { number, failure: failureLabel(next.decision?.failure) })
          : tr('已批准 #{number}', { number }),
      ),
  });
  const reject = useMutation({
    ...rejectRequestMutation(),
    onSuccess: (next) => done(next, tr('已拒绝 #{number}', { number })),
  });
  const withdraw = useMutation({
    ...withdrawRequestMutation(),
    onSuccess: (next) => done(next, tr('已撤回 #{number}', { number })),
  });

  // The submitter who may also approve is approving their own request.
  const own = r.can.withdraw;
  const secret = r.kind !== 'kms_sign';
  const rejectError =
    reject.error instanceof ApiError && reject.error.fields.some((f) => f.code === 'reason_required')
      ? messageFor('reason_required')
      : undefined;

  return (
    <div className={styles.page}>
      <section
        className={clsx(layout.island, styles.main)}
        aria-label={tr('请求 #{number}', { number })}
        data-surface
      >
        <div className={styles.head}>
          <h1 className={styles.title}>#{number}</h1>
          <Tag variant="outline">{kindLabels[r.kind]}</Tag>
          <span className={layout.spacer} />
          {r.can.withdraw && (
            <Button variant="secondary" onClick={() => setOpen('withdraw')}>
              {tr('撤回')}
            </Button>
          )}
          {r.can.reject && (
            <Button variant="dangerText" onClick={() => setOpen('reject')}>
              {tr('拒绝')}
            </Button>
          )}
          {r.can.approve && (
            <Button variant="primary" onClick={() => setOpen('approve')}>
              {tr('批准')}
            </Button>
          )}
        </div>
        <Track request={r} />
        <Outcome request={r} />
        <dl className={styles.dl}>
          <dt>{tr('对象')}</dt>
          <dd className={styles.mono}>{targetLabel(r)}</dd>
          <dt>{tr('提交人')}</dt>
          <dd>
            {r.submitter.name}
            {r.submitter.type === 'machine' && <span className={styles.muted}>{tr('（机器身份）')}</span>}
          </dd>
          <dt>{tr('变更说明')}</dt>
          <dd>{r.note || EMPTY}</dd>
          {r.kind === 'kms_sign' && (
            <>
              <dt>{tr('签名密钥')}</dt>
              <dd>
                <Link
                  to="/o/$org/kms/$project/$key"
                  params={{ org, project: r.project, key: r.kms_key ?? '' }}
                  className={styles.mono}
                >
                  {r.kms_key}
                </Link>
              </dd>
              <dt>{tr('算法')}</dt>
              <dd className={styles.mono}>
                {r.algorithm}
                {r.scheme && r.algorithm?.startsWith('rsa')
                  ? ` ${r.scheme === 'pss' ? 'PSS' : 'PKCS #1 v1.5'}`
                  : ''}
              </dd>
              <dt>{tr('制品摘要')}</dt>
              <dd className={styles.mono}>sha256:{r.digest}</dd>
            </>
          )}
          {r.kind === 'environment_rollback' && r.rollback_to && (
            <>
              <dt>{tr('回滚到')}</dt>
              <dd>{dateTime(r.rollback_to)}</dd>
            </>
          )}
          {r.kind === 'secret_rollback' && r.version !== undefined && (
            <>
              <dt>{tr('回滚到')}</dt>
              <dd>{tr('版本 {version}', { version: r.version })}</dd>
            </>
          )}
        </dl>
        {secret && r.items.length > 0 && <Items org={org} request={r} />}
        {r.signature && (
          <Section title={tr('签名值')}>
            <code className={styles.signature}>{r.signature}</code>
          </Section>
        )}
      </section>
      <ConfirmDialog
        open={open === 'approve'}
        onOpenChange={(o) => !o && close()}
        title={tr('批准请求 #{number}？', { number })}
        description={
          own
            ? tr('这条请求由你提交，批准后标记为自行批准并立即执行。')
            : secret
              ? tr('批准后改动以提交人的身份立即生效。')
              : tr('批准后调用方取回签名值。')
        }
        confirmLabel={tr('批准')}
        pending={approve.isPending}
        error={approve.error ? errorMessage(approve.error) : undefined}
        onConfirm={() => approve.mutate({ path })}
      />
      <ConfirmDialog
        open={open === 'reject'}
        onOpenChange={(o) => {
          if (o) return;
          close();
          setReason('');
          reject.reset();
        }}
        title={tr('拒绝请求 #{number}？', { number })}
        description={tr('提交人在「我提交的」中看到拒绝原因。')}
        confirmLabel={tr('拒绝')}
        danger
        confirmDisabled={reason.trim() === ''}
        pending={reject.isPending}
        error={reject.error && !rejectError ? errorMessage(reject.error) : undefined}
        onConfirm={() => reject.mutate({ path, body: { reason: reason.trim() } })}
      >
        <Field label={tr('拒绝原因')} error={rejectError}>
          {(f) => (
            <Textarea
              id={f.id}
              aria-describedby={f.describedBy}
              invalid={f.invalid}
              rows={3}
              maxLength={500}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          )}
        </Field>
      </ConfirmDialog>
      <ConfirmDialog
        open={open === 'withdraw'}
        onOpenChange={(o) => !o && close()}
        title={tr('撤回请求 #{number}？', { number })}
        description={secret ? tr('撤回后改动不会生效。') : tr('撤回后调用方取不到签名值。')}
        confirmLabel={tr('撤回')}
        pending={withdraw.isPending}
        error={withdraw.error ? errorMessage(withdraw.error) : undefined}
        onConfirm={() => withdraw.mutate({ path })}
      />
    </div>
  );
}

/**
 * The way of the request, from being sent to being decided. A decision made
 * here runs the line through to the end, where the check or cross is drawn.
 */
function Track({ request: r }: { request: ApprovalRequestDetail }) {
  const waiting = r.status === 'pending';
  const good = r.status === 'approved';
  return (
    <ol className={styles.track} data-status={r.status} aria-label={tr('进度')}>
      <li className={styles.stop}>
        <span className={styles.node} aria-hidden>
          <Check size={12} strokeWidth={3} />
        </span>
        <span className={styles.stopText}>
          <strong>{tr('提交')}</strong>
          <span className={styles.meta}>{dateTime(r.submitted_at)}</span>
        </span>
      </li>
      <li className={styles.line} aria-hidden />
      <li className={styles.stop}>
        <span key={r.status} className={clsx(styles.node, styles.last)} aria-hidden>
          {!waiting && (good ? <Check size={12} strokeWidth={3} /> : <X size={12} strokeWidth={3} />)}
        </span>
        <span className={styles.stopText}>
          <strong>{statusLabels[r.status]}</strong>
          <span className={styles.meta}>
            {waiting
              ? tr('{expiresAt} 到期', { expiresAt: dateTime(r.expires_at) })
              : r.decision
                ? dateTime(r.decision.at)
                : EMPTY}
          </span>
        </span>
      </li>
    </ol>
  );
}

/** How the request ended, above its facts. */
function Outcome({ request: r }: { request: ApprovalRequestDetail }) {
  const d = r.decision;
  if (!d) return null;
  switch (r.status) {
    case 'approved':
      return (
        <div className={styles.outcome}>
          <span>
            {tr('由 {by} 批准', { by: d.by })} {d.self_approved && <Tag variant="weak">{tr('自行批准')}</Tag>}
          </span>
        </div>
      );
    case 'rejected':
      return (
        <div className={clsx(styles.outcome, styles.outcomeDanger)}>
          <span>{tr('由 {by} 拒绝：{reason}', { by: d.by, reason: d.reason })}</span>
        </div>
      );
    case 'failed':
      return (
        <div className={clsx(styles.outcome, styles.outcomeDanger)}>
          <span>
            {tr('由 {by} 批准，但无法执行：{failure}', { by: d.by, failure: failureLabel(d.failure) })}
            {d.self_approved && <Tag variant="weak">{tr('自行批准')}</Tag>}
          </span>
        </div>
      );
    case 'withdrawn':
      return (
        <div className={styles.outcome}>
          <span>{tr('提交人已撤回')}</span>
        </div>
      );
    case 'expired':
      return (
        <div className={styles.outcome}>
          <span>{tr('到期时无人处理，请求已过期')}</span>
        </div>
      );
    default:
      return null;
  }
}

function Section({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  const id = useId();
  return (
    <section className={styles.section} aria-labelledby={id}>
      <div className={styles.sectionHead}>
        <h2 id={id} className={layout.sectionLabel}>
          {title}
        </h2>
        <span className={layout.spacer} />
        {action}
      </div>
      {children}
    </section>
  );
}

function Value({ value }: { value: ApprovalValue | undefined }) {
  if (!value) return <span className={styles.muted}>{EMPTY}</span>;
  if (value.ref_label)
    return <span className={styles.value}>{tr('引用 {refLabel}', { refLabel: value.ref_label })}</span>;
  if (value.value_type === 'file')
    return (
      <span className={styles.value}>
        {tr('文件 {fileName}（{size}）', { fileName: value.file_name ?? '', size: bytes(value.size) })}
      </span>
    );
  return <span className={styles.value}>{value.value}</span>;
}

/** The keys a secret request touches; the values show briefly on request. */
function Items({ org, request: r }: { org: string; request: ApprovalRequestDetail }) {
  const toast = useToast();
  const read = useMutation(readApprovalValuesMutation());
  const [shown, setShown] = useState<Map<number, ApprovalItemValues> | null>(null);

  useEffect(() => {
    if (!shown) return;
    const timer = setTimeout(() => setShown(null), REVEAL_FOR);
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') setShown(null);
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [shown]);

  const show = () =>
    read.mutate(
      { path: { org, number: r.number } },
      {
        onSuccess: (out) => setShown(new Map(out.items.map((v) => [v.position, v]))),
        onError: (err) => toast(errorMessage(err)),
      },
    );
  const rollback = r.kind === 'secret_rollback';

  return (
    <Section
      title={tr('改动')}
      action={
        r.can.values && (
          <RevealButton
            size="sm"
            what={tr('值')}
            shown={shown !== null}
            pending={read.isPending}
            onClick={() => (shown ? setShown(null) : show())}
          />
        )
      }
    >
      <div className={styles.scroll}>
        <table className={clsx(layout.table, layout.dense, styles.items)}>
          <thead>
            <tr>
              <th scope="col">{tr('键名')}</th>
              <th scope="col" className={styles.colOp}>
                {tr('改动')}
              </th>
              {r.can.values && (
                <>
                  <th scope="col">{rollback ? tr('当前值') : tr('改动前')}</th>
                  {!rollback && <th scope="col">{tr('改动后')}</th>}
                </>
              )}
            </tr>
          </thead>
          <tbody>
            {r.items.map((it) => {
              const v = shown?.get(it.position);
              const cell = (side: 'before' | 'after') => {
                if (!shown) return <Dots />;
                if (!v) return <span className={styles.muted}>{tr('无权查看')}</span>;
                return <Value value={v[side]} />;
              };
              return (
                <tr key={it.position}>
                  <th scope="row" className={styles.mono}>
                    {keyPath(it.folder, it.key)}
                    {it.new_key && (
                      <span className={styles.muted}> {tr('改名为 {newKey}', { newKey: it.new_key })}</span>
                    )}
                  </th>
                  <td>{opLabels[it.op]}</td>
                  {r.can.values && (
                    <>
                      <td>
                        {it.op === 'create' ? <span className={styles.muted}>{EMPTY}</span> : cell('before')}
                      </td>
                      {!rollback && (
                        <td>
                          {it.op === 'delete' ? <span className={styles.muted}>{EMPTY}</span> : cell('after')}
                        </td>
                      )}
                    </>
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Section>
  );
}
