import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { Check, FileArchive, FileKey } from 'lucide-react';
import { type FormEvent, type ReactNode, useEffect, useId, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  getMetaQueryKey,
  getRestoreOptions,
  startRestoreMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { RestoreStatus } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { bytes, dateTime, EMPTY } from '@/lib/format';
import { swapInPlace } from '@/lib/motion';
import { Button, Field, Input, layout, Textarea, useFileDrop } from '@/ui';
import { EntryPage, ErrorBanner, entryStyles, Stepper, useStep } from './EntryLayout';
import {
  hasPrivateKey,
  kitFingerprint,
  MAX_SNAPSHOT,
  readSnapshot,
  recoveryCode,
  type SnapshotInfo,
  sameFingerprint,
  stepOf,
} from './restore';
import styles from './restore.module.css';

const STEPS = [tr('上传快照包'), tr('上传急救恢复卡'), tr('恢复数据')];
const POLL_MS = 500;
const CODE_INVALID = tr('根密钥恢复码格式不正确');

interface Kit {
  file: File;
  fingerprint?: string;
}

/** First run, restore from a snapshot: the snapshot, the recovery kit, then the progress. */
export function SetupRestorePage() {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const titleId = useId();
  const [step, setStep] = useStep();
  const [snapshot, setSnapshot] = useState<{ file: File; info: SnapshotInfo } | null>(null);
  const [backupKey, setBackupKey] = useState('');
  const [keyError, setKeyError] = useState<string>();
  const [kit, setKit] = useState<Kit | null>(null);
  /** The recovery code typed in place of the kit file. */
  const [typing, setTyping] = useState(false);
  const [code, setCode] = useState('');
  const [codeError, setCodeError] = useState<string>();
  /** An error the server returned for the files, shown at the step that fixes it. */
  const [serverError, setServerError] = useState<{ step: number; code: string } | null>(null);

  const status = useQuery({
    ...getRestoreOptions(),
    refetchInterval: (q) =>
      step === 2 && (!q.state.data || q.state.data.state === 'running') ? POLL_MS : false,
  });

  // A restore already running, e.g. after reloading the page, shows its progress.
  useEffect(() => {
    if (status.data?.state === 'running') setStep(2);
  }, [status.data?.state, setStep]);

  /** The instance was initialized meanwhile; this page cannot open again. */
  const leave = () => {
    qc.removeQueries({ queryKey: getMetaQueryKey() });
    void navigate({ to: '/' });
  };

  const start = useMutation({
    ...startRestoreMutation(),
    onSuccess: (data) => {
      qc.setQueryData(getRestoreOptions().queryKey, data);
      setStep(2);
    },
    onError: (err) => {
      if (!(err instanceof ApiError)) return;
      if (err.code === 'already_initialized') return leave();
      if (err.code === 'restore_running') {
        void status.refetch();
        return setStep(2);
      }
      const at = stepOf(err.code);
      if (at !== undefined) {
        setServerError({ step: at, code: err.code });
        setStep(at);
      }
    },
  });

  const chooseSnapshot = async (file: File) => {
    setServerError(null);
    setSnapshot({ file, info: await readSnapshot(file) });
  };

  const chooseKit = async (file: File) => {
    setServerError(null);
    setKit({ file, fingerprint: kitFingerprint(await file.slice(0, 64 * 1024).text()) });
  };

  const snapshotError = snapshot?.info.error
    ? snapshot.info.error === 'file_too_large'
      ? tr('快照包超过 {max} 的上限', { max: bytes(MAX_SNAPSHOT) })
      : messageFor(snapshot.info.error)
    : undefined;
  const kitError = !kit
    ? undefined
    : !kit.fingerprint
      ? messageFor('kit_invalid')
      : snapshot?.info.fingerprint && !sameFingerprint(snapshot.info.fingerprint, kit.fingerprint)
        ? messageFor('kit_mismatch')
        : undefined;
  const stepError = serverError?.step === step ? messageFor(serverError.code) : undefined;
  const otherError =
    start.isError && !(start.error instanceof ApiError && stepOf(start.error.code) !== undefined)
      ? errorMessage(start.error)
      : undefined;

  const next = () => {
    if (!snapshot || snapshotError) return;
    if (snapshot.info.encrypted && !hasPrivateKey(backupKey)) {
      setKeyError(
        backupKey.trim() ? messageFor('backup_key_invalid') : tr('快照包已用备份公钥加密，需要对应私钥'),
      );
      return;
    }
    setStep(1);
  };

  const begin = () => {
    if (!snapshot) return;
    const backup = snapshot.info.encrypted ? { backup_key: backupKey.trim() } : {};
    if (typing) {
      const typed = recoveryCode(code);
      if (!typed) {
        setCodeError(CODE_INVALID);
        return;
      }
      setServerError(null);
      start.mutate({ body: { snapshot: snapshot.file, recovery_code: typed, ...backup } });
      return;
    }
    if (!kit || kitError) return;
    setServerError(null);
    start.mutate({ body: { snapshot: snapshot.file, recovery_kit: kit.file, ...backup } });
  };

  const switchKit = () =>
    swapInPlace(
      () => {
        setTyping(!typing);
        setServerError(null);
        setCodeError(undefined);
      },
      typing ? 'backward' : 'forward',
    );

  const onSubmit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (step === 0) next();
    else if (step === 1) begin();
  };

  const back = () => {
    if (step === 0) void navigate({ to: '/setup' });
    else setStep(step - 1);
  };

  const again = () => {
    start.reset();
    setServerError(null);
    setStep(0);
  };

  const done = status.data?.state === 'succeeded';
  const failed = status.data?.state === 'failed';

  return (
    <EntryPage wide>
      <h1 className={entryStyles.title}>{tr('从快照恢复')}</h1>
      <Stepper label={tr('恢复步骤')} steps={STEPS} current={done ? STEPS.length : step} />
      <form className={entryStyles.flow} onSubmit={onSubmit} noValidate>
        <section className={entryStyles.section} aria-labelledby={titleId}>
          {step === 0 && (
            <>
              <h2 id={titleId} className={entryStyles.sectionTitle}>
                {tr('选择快照包')}
              </h2>
              {stepError && <ErrorBanner>{stepError}</ErrorBanner>}
              <FilePicker
                label={tr('快照包')}
                accept=".snap,.age,application/octet-stream"
                icon={<FileArchive size={20} strokeWidth={1.8} />}
                file={snapshot?.file}
                hint={tr('从存储目标取回的 .snap 或 .snap.age 文件，最大 {max}', {
                  max: bytes(MAX_SNAPSHOT),
                })}
                meta={snapshot && !snapshotError ? describeSnapshot(snapshot.info) : undefined}
                error={snapshotError}
                onChoose={(f) => void chooseSnapshot(f)}
              />
              {snapshot?.info.encrypted && (
                <Field
                  label={tr('备份私钥')}
                  hint={tr(
                    '与设置的备份公钥成对的 age 私钥，以 AGE-SECRET-KEY- 开头；只用于本次恢复，不保存',
                  )}
                  error={keyError}
                >
                  {({ id, describedBy, invalid }) => (
                    <Textarea
                      id={id}
                      mono
                      rows={3}
                      autoComplete="off"
                      aria-describedby={describedBy}
                      invalid={invalid}
                      value={backupKey}
                      onChange={(e) => {
                        setBackupKey(e.target.value);
                        setKeyError(undefined);
                      }}
                    />
                  )}
                </Field>
              )}
            </>
          )}
          {step === 1 && (
            <>
              <h2 id={titleId} className={entryStyles.sectionTitle}>
                {typing ? tr('输入根密钥恢复码') : tr('选择急救恢复卡')}
              </h2>
              {(stepError || otherError) && <ErrorBanner>{stepError ?? otherError}</ErrorBanner>}
              {typing ? (
                <Field
                  label={tr('根密钥恢复码')}
                  hint={tr('急救恢复卡上的根密钥恢复码，不区分大小写，可以省略分隔符')}
                  error={codeError}
                >
                  {({ id, describedBy, invalid }) => (
                    <Input
                      id={id}
                      size="lg"
                      mono
                      autoComplete="off"
                      spellCheck={false}
                      aria-describedby={describedBy}
                      invalid={invalid}
                      value={code}
                      onChange={(e) => {
                        setCode(e.target.value);
                        setCodeError(undefined);
                        setServerError(null);
                      }}
                    />
                  )}
                </Field>
              ) : (
                <FilePicker
                  label={tr('急救恢复卡')}
                  accept=".txt,text/plain"
                  icon={<FileKey size={20} strokeWidth={1.8} />}
                  file={kit?.file}
                  hint={tr('初始化源实例时下载的 envark-recovery-kit.txt')}
                  meta={
                    kit?.fingerprint && !kitError
                      ? tr('急救恢复卡，实例指纹 {fingerprint}', { fingerprint: kit.fingerprint })
                      : undefined
                  }
                  error={kitError}
                  onChoose={(f) => void chooseKit(f)}
                />
              )}
              <div className={styles.alternative}>
                <Button variant="link" size="sm" onClick={switchKit} disabled={start.isPending}>
                  {typing ? tr('改为上传急救恢复卡') : tr('改为输入根密钥恢复码')}
                </Button>
              </div>
              {snapshot && (
                <dl className={entryStyles.props}>
                  <dt>{tr('快照包')}</dt>
                  <dd className={entryStyles.mono}>{snapshot.file.name}</dd>
                  <dt>{tr('实例指纹')}</dt>
                  <dd className={entryStyles.mono}>{snapshot.info.fingerprint ?? EMPTY}</dd>
                </dl>
              )}
            </>
          )}
          {step === 2 && <Progress titleId={titleId} status={status.data} />}
        </section>
        {step < 2 && (
          <div className={entryStyles.footer}>
            <Button size="lg" onClick={back} disabled={start.isPending}>
              {tr('上一步')}
            </Button>
            <span className={layout.spacer} />
            {step === 1 && start.isPending && (
              <span className={entryStyles.footerHint}>{tr('正在上传并校验')}</span>
            )}
            {step === 0 ? (
              <Button
                type="submit"
                variant="primary"
                size="lg"
                disabled={!snapshot || Boolean(snapshotError)}
              >
                {tr('下一步')}
              </Button>
            ) : (
              <Button
                type="submit"
                variant="primary"
                size="lg"
                pending={start.isPending}
                disabled={typing ? !code.trim() || Boolean(codeError) : !kit || Boolean(kitError)}
              >
                {tr('开始恢复')}
              </Button>
            )}
          </div>
        )}
        {step === 2 && (done || failed) && (
          <div className={entryStyles.footer}>
            {failed && (
              <Button size="lg" onClick={again}>
                {tr('重新选择文件')}
              </Button>
            )}
            <span className={layout.spacer} />
            {done && (
              <Button
                variant="primary"
                size="lg"
                onClick={() => {
                  qc.removeQueries({ queryKey: getMetaQueryKey() });
                  void navigate({ to: '/login' });
                }}
              >
                {tr('前往登录')}
              </Button>
            )}
          </div>
        )}
      </form>
    </EntryPage>
  );
}

function describeSnapshot(info: SnapshotInfo): string {
  if (info.encrypted) return tr('快照包，已用备份公钥加密');
  const parts = [
    info.version ? tr('快照包，来自 EnvArk {version}', { version: info.version }) : tr('快照包'),
  ];
  if (info.createdAt) parts.push(tr('生成于 {createdAt}', { createdAt: dateTime(info.createdAt) }));
  return parts.join(tr('，'));
}

/** A file to upload, dragged in or picked with the button. */
function FilePicker({
  label,
  accept,
  icon,
  file,
  hint,
  meta,
  error,
  onChoose,
}: {
  label: string;
  accept: string;
  icon: ReactNode;
  file?: File;
  hint: string;
  meta?: string;
  error?: string;
  onChoose: (file: File) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const zone = useRef<HTMLDivElement>(null);
  const drag = useFileDrop(zone, onChoose);
  const errorId = useId();
  return (
    <div ref={zone} className={clsx(styles.file, error && styles.invalid)} data-drag={drag ?? undefined}>
      <span className={styles.icon} aria-hidden>
        {icon}
      </span>
      <div className={styles.fileText}>
        <span className={styles.fileName}>
          {file ? file.name : tr('拖入{label}，或点按钮选择', { label })}
        </span>
        {error ? (
          <span id={errorId} className={styles.fileError} role="alert">
            {error}
          </span>
        ) : (
          <span className={styles.fileMeta}>{meta ?? hint}</span>
        )}
      </div>
      {file && <span className={styles.size}>{bytes(file.size)}</span>}
      <input
        ref={input}
        type="file"
        className="sr-only"
        accept={accept}
        aria-label={label}
        aria-describedby={error ? errorId : undefined}
        tabIndex={-1}
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (f) onChoose(f);
          e.target.value = '';
        }}
      />
      <Button variant={file ? 'secondary' : 'primary'} size="lg" onClick={() => input.current?.click()}>
        {file ? tr('更换') : tr('选择{label}', { label })}
      </Button>
    </div>
  );
}

function Progress({ titleId, status }: { titleId: string; status?: RestoreStatus }) {
  const state = status?.state ?? 'running';
  const total = status?.rows_total ?? 0;
  const written = status?.rows_written ?? 0;
  const percent =
    state === 'succeeded' ? 100 : total > 0 ? Math.min(99, Math.floor((written / total) * 100)) : 0;
  const writing = state === 'running';
  const title = state === 'succeeded' ? tr('恢复完成') : state === 'failed' ? tr('恢复失败') : tr('正在恢复');
  return (
    <>
      <div className={styles.progressHead}>
        <h2 id={titleId} className={entryStyles.sectionTitle}>
          {title}
        </h2>
        <span className={styles.percent}>{percent}%</span>
      </div>
      {state === 'failed' && <ErrorBanner>{messageFor(status?.error_code || 'restore_failed')}</ErrorBanner>}
      <div
        className={styles.bar}
        role="progressbar"
        aria-label={tr('恢复进度')}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
      >
        <div className={styles.barFill} style={{ width: `${percent}%` }} />
      </div>
      <ol className={styles.tasks}>
        <Task done>{tr('校验快照包与急救恢复卡')}</Task>
        {status?.upgrade && (
          <Task
            done={state === 'succeeded'}
            active={writing}
            detail={`${status.source_version ?? EMPTY} → ${status.target_version ?? EMPTY}`}
          >
            {tr('迁移到 {targetVersion}', { targetVersion: status.target_version ?? tr('当前版本') })}
          </Task>
        )}
        <Task
          done={state === 'succeeded'}
          active={writing}
          detail={total > 0 ? tr('已写入 {written} 行，共 {total} 行', { written, total }) : undefined}
        >
          {tr('写入数据')}
        </Task>
      </ol>
      {state === 'succeeded' && (
        <>
          <dl className={entryStyles.props}>
            <dt>{tr('实例指纹')}</dt>
            <dd className={entryStyles.mono}>{status?.fingerprint ?? EMPTY}</dd>
            <dt>{tr('快照时间')}</dt>
            <dd>{status?.snapshot_created_at ? dateTime(status.snapshot_created_at) : EMPTY}</dd>
          </dl>
          <p className={styles.note}>{tr('用快照中的账号登录。原有的急救恢复卡继续有效。')}</p>
        </>
      )}
      {state === 'failed' && <p className={styles.note}>{tr('没有写入任何数据，可以重新选择文件。')}</p>}
    </>
  );
}

function Task({
  done,
  active,
  detail,
  children,
}: {
  done?: boolean;
  active?: boolean;
  detail?: string;
  children: ReactNode;
}) {
  return (
    <li className={clsx(styles.task, done && styles.taskDone, active && !done && styles.taskActive)}>
      <span className={styles.taskMark} aria-hidden>
        {done && <Check size={12} strokeWidth={2.8} />}
      </span>
      <span>
        {children}
        {done && <span className="sr-only">{tr('（已完成）')}</span>}
      </span>
      {detail && <span className={styles.taskDetail}>{detail}</span>}
    </li>
  );
}
