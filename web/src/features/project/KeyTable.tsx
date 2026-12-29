import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { Share2, Undo2, Upload, X } from 'lucide-react';
import { type MouseEvent, useRef, useState } from 'react';
import type { Secret } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { useFlipRows } from '@/lib/flip';
import { bytes, EMPTY, relativeTime } from '@/lib/format';
import {
  Button,
  type ChangeMark,
  ChangeTag,
  IconButton,
  Input,
  layout,
  Tag,
  Textarea,
  useFileDrop,
} from '@/ui';
import { Dots, RefLink, Stamp, typeName } from './bits';
import styles from './KeyTable.module.css';
import { Select } from './Select';
import type { Draft, RowIssue, StagedAction, TextType, ValueDraft } from './staged';

export interface Row {
  /** Secret id, or the draft id of a new key. */
  id: string;
  secret?: Secret;
  draft?: Draft;
  mark: ChangeMark | null;
}

interface KeyTableProps {
  org: string;
  rows: Row[];
  /** Writes the folder before each key, for the 全部 view. */
  showFolder: boolean;
  selectedId?: string;
  issues: Record<string, RowIssue>;
  fileSizeLimit: number;
  onSelect: (secretId: string) => void;
  /** 分享: a one-time link to the value of a saved key. */
  onShare: (secret: Secret) => void;
  dispatch: (action: StagedAction) => void;
}

type ValueType = 'text' | 'multiline' | 'file';

const typeOptions: { value: ValueType; label: string }[] = [
  { value: 'text', label: tr('单行') },
  { value: 'multiline', label: tr('多行') },
  { value: 'file', label: tr('文件') },
];

/** The keys of the selected folder, editable in place. */
export function KeyTable({
  org,
  rows,
  showFolder,
  selectedId,
  issues,
  fileSizeLimit,
  onSelect,
  onShare,
  dispatch,
}: KeyTableProps) {
  // The row whose value box should take focus when it appears.
  const [focusId, setFocusId] = useState<string>();
  const body = useFlipRows<HTMLTableSectionElement>();
  return (
    <table className={clsx(layout.table, styles.table)}>
      <colgroup>
        <col className={styles.cKey} />
        <col className={styles.cValue} />
        <col className={styles.cType} />
        <col className={styles.cTime} />
      </colgroup>
      <thead>
        <tr>
          <th scope="col">{tr('键名')}</th>
          <th scope="col">{tr('值')}</th>
          <th scope="col">{tr('类型')}</th>
          <th scope="col">{tr('最后修改')}</th>
        </tr>
      </thead>
      <tbody ref={body}>
        {rows.map((row) => (
          <KeyRow
            key={row.id}
            org={org}
            row={row}
            showFolder={showFolder}
            selected={row.secret !== undefined && row.secret.id === selectedId}
            issue={issues[row.id]}
            fileSizeLimit={fileSizeLimit}
            focus={focusId === row.id}
            onSelect={onSelect}
            onShare={onShare}
            onEdit={(id) => setFocusId(id)}
            dispatch={dispatch}
          />
        ))}
      </tbody>
    </table>
  );
}

interface KeyRowProps {
  org: string;
  row: Row;
  showFolder: boolean;
  selected: boolean;
  issue?: RowIssue;
  fileSizeLimit: number;
  focus: boolean;
  onSelect: (secretId: string) => void;
  onShare: (secret: Secret) => void;
  onEdit: (id: string) => void;
  dispatch: (action: StagedAction) => void;
}

function isInteractive(e: MouseEvent) {
  return (e.target as HTMLElement).closest('input, textarea, button, a, [role="combobox"]') !== null;
}

function folderPrefix(folder: string) {
  return folder === '/' ? '/' : `${folder}/`;
}

/** The key has a change waiting for approval; opens the request. */
function PendingMark({ org, number }: { org: string; number: number }) {
  return (
    <Link
      to="/o/$org/approvals/$number"
      params={{ org, number: String(number) }}
      className={styles.pendingMark}
      aria-label={tr('待审批，请求 #{number}', { number })}
    >
      <Tag variant="outline">{tr('待审批')}</Tag>
    </Link>
  );
}

function KeyRow({
  org,
  row,
  showFolder,
  selected,
  issue,
  fileSizeLimit,
  focus,
  onSelect,
  onShare,
  onEdit,
  dispatch,
}: KeyRowProps) {
  const { secret: s, draft: d, mark } = row;
  const isNew = !s;
  const editing = Boolean(d && !d.deleted && (isNew || s?.can.write));
  const key = d?.key ?? s?.key ?? '';
  const folder = d?.folder ?? s?.folder ?? '/';
  // A row just added is not yet wrong: its empty key is flagged once the
  // member leaves the field. Saving stays disabled either way.
  const [keyLeft, setKeyLeft] = useState(false);
  const keyIssue = issue?.field === 'key' && !(isNew && !d?.key && !keyLeft) ? issue : undefined;

  const select = (e: MouseEvent) => {
    if (s && !isInteractive(e)) onSelect(s.id);
  };
  const edit = (patch: { key?: string; value?: ValueDraft | null }) =>
    dispatch({ type: 'edit', id: row.id, secret: s, ...patch });

  const undoLabel = isNew
    ? tr('移除此行')
    : d?.deleted
      ? tr('撤销删除')
      : mark
        ? tr('撤销改动')
        : tr('取消修改');

  return (
    <tr
      className={clsx(styles.row, s && styles.clickable, selected && styles.selected)}
      onClick={select}
      aria-selected={s ? selected : undefined}
      data-flip={row.id}
      data-fresh={isNew ? '' : undefined}
    >
      <th scope="row" className={styles.keyCell}>
        {editing && d ? (
          <div className={styles.stack}>
            <div className={styles.inline}>
              {showFolder && <span className={styles.folder}>{folderPrefix(folder)}</span>}
              <Input
                size="inline"
                mono
                value={d.key}
                placeholder={tr('键名')}
                aria-label={isNew ? tr('新密钥的键名') : tr('{key} 的键名', { key: s?.key })}
                invalid={Boolean(keyIssue)}
                autoFocus={isNew && !d.key && !d.value}
                onChange={(e) => edit({ key: e.target.value })}
                onBlur={() => setKeyLeft(true)}
              />
              {mark && (
                <span className={styles.markIn}>
                  <ChangeTag mark={mark} />
                </span>
              )}
            </div>
            {keyIssue && <span className={layout.errorText}>{keyIssue.message}</span>}
          </div>
        ) : (
          <div className={styles.inline}>
            {s ? (
              <button
                type="button"
                className={clsx(styles.key, mark === 'removed' && styles.removed)}
                onClick={() => onSelect(s.id)}
              >
                {showFolder && <span className={styles.folder}>{folderPrefix(folder)}</span>}
                {key}
              </button>
            ) : (
              <span className={styles.key}>{key}</span>
            )}
            {mark && (
              <span className={styles.markIn}>
                <ChangeTag mark={mark} />
              </span>
            )}
            {s?.ref?.broken && <Tag variant="danger">{tr('来源已删除')}</Tag>}
            {s?.pending_request && <PendingMark org={org} number={s.pending_request} />}
            {s?.rotated && <Tag variant="outline">{tr('自动轮换')}</Tag>}
          </div>
        )}
      </th>
      <td className={clsx(editing && styles.editCell)}>
        {editing && d ? (
          <EditValue
            org={org}
            secret={s}
            draft={d}
            issue={issue?.field === 'value' ? issue : undefined}
            fileSizeLimit={fileSizeLimit}
            focus={focus}
            onChange={(value) => edit({ value })}
          />
        ) : (
          <ShowValue
            org={org}
            secret={s}
            removed={mark === 'removed'}
            onEdit={
              s?.can.write && !d?.deleted && !s.ref
                ? () => {
                    onEdit(s.id);
                    dispatch({ type: 'edit', id: s.id, secret: s });
                  }
                : undefined
            }
          />
        )}
      </td>
      <td className={clsx(editing && styles.editCell)}>
        {editing && d ? (
          <EditType secret={s} draft={d} onChange={(value) => edit({ value })} />
        ) : (
          typeName(s?.value_type ?? 'text')
        )}
      </td>
      <td className={clsx(editing && styles.editCell)}>
        <div className={styles.timeCell}>
          {mark || !s ? (
            <span className={layout.muted}>{EMPTY}</span>
          ) : (
            <Stamp time={relativeTime(s.updated.at)} by={s.updated.by} />
          )}
          {s?.can.read && !d && !mark && (
            <IconButton
              label={tr('分享 {key}', { key: s.key })}
              size="sm"
              className={clsx(styles.undo, styles.onRow)}
              onClick={() => onShare(s)}
            >
              <Share2 size={14} strokeWidth={2.2} aria-hidden />
            </IconButton>
          )}
          {d && (
            <IconButton
              label={undoLabel}
              size="sm"
              className={styles.undo}
              onClick={() =>
                dispatch(
                  d.deleted && s
                    ? { type: 'undelete', id: row.id, secret: s }
                    : { type: 'revert', id: row.id },
                )
              }
            >
              {isNew ? (
                <X size={14} strokeWidth={2.2} aria-hidden />
              ) : (
                <Undo2 size={14} strokeWidth={2.2} aria-hidden />
              )}
            </IconButton>
          )}
        </div>
      </td>
    </tr>
  );
}

function ShowValue({
  org,
  secret: s,
  removed,
  onEdit,
}: {
  org: string;
  secret?: Secret;
  removed: boolean;
  onEdit?: () => void;
}) {
  if (!s) return <Dots />;
  if (!s.can.read) return <span className={layout.muted}>{tr('无权查看')}</span>;
  if (s.ref)
    return (
      <RefLink
        org={org}
        project={s.ref.project}
        environment={s.ref.environment}
        folder={s.ref.folder}
        keyName={s.ref.key}
        secretId={s.ref.secret_id}
        broken={s.ref.broken || removed}
      />
    );
  if (s.value_type === 'file') {
    const file = (
      <span className={styles.file}>
        <span className={styles.fileName}>{s.file_name ?? EMPTY}</span>
        <span className={layout.muted}>{bytes(s.size)}</span>
      </span>
    );
    if (!onEdit) return file;
    return (
      <button
        type="button"
        className={styles.valueButton}
        aria-label={tr('修改 {key} 的值', { key: s.key })}
        onClick={onEdit}
      >
        {file}
      </button>
    );
  }
  if (!onEdit) return <Dots />;
  return (
    <button
      type="button"
      className={styles.valueButton}
      aria-label={tr('修改 {key} 的值', { key: s.key })}
      onClick={onEdit}
    >
      <Dots />
    </button>
  );
}

function currentType(s: Secret | undefined, d: Draft): ValueType | 'ref' {
  const v = d.value;
  if (v?.kind === 'text') return v.type;
  if (v?.kind === 'file') return 'file';
  if (v?.kind === 'ref' || v?.kind === 'localize') return 'ref';
  if (s?.ref) return 'ref';
  return s?.value_type ?? 'text';
}

function EditType({
  secret: s,
  draft: d,
  onChange,
}: {
  secret?: Secret;
  draft: Draft;
  onChange: (v: ValueDraft | null) => void;
}) {
  const type = currentType(s, d);
  if (type === 'ref') return typeName('text');
  return (
    <Select
      size="inline"
      value={type}
      options={typeOptions}
      aria-label={tr('{key} 的类型', { key: d.key || tr('新密钥') })}
      onChange={(t) => {
        if (s && t === s.value_type) return onChange(null);
        if (t === 'file') return onChange({ kind: 'file', data: '', name: '', size: 0 });
        const text = d.value?.kind === 'text' ? d.value.value : '';
        onChange({ kind: 'text', type: t, value: t === 'text' ? text.replace(/\r?\n/g, ' ') : text });
      }}
    />
  );
}

function EditValue({
  org,
  secret: s,
  draft: d,
  issue,
  fileSizeLimit,
  focus,
  onChange,
}: {
  org: string;
  secret?: Secret;
  draft: Draft;
  issue?: RowIssue;
  fileSizeLimit: number;
  focus: boolean;
  onChange: (v: ValueDraft | null) => void;
}) {
  const type = currentType(s, d);
  const v = d.value;

  if (v?.kind === 'ref')
    return (
      <RefLink
        org={org}
        project={v.source.project}
        environment={v.source.environment}
        folder={v.source.folder}
        keyName={v.source.key}
        secretId={v.source.secretId}
      />
    );
  if (v?.kind === 'localize') return <span className={layout.muted}>{tr('来源当前的值')}</span>;
  if (type === 'ref' && s?.ref)
    return (
      <RefLink
        org={org}
        project={s.ref.project}
        environment={s.ref.environment}
        folder={s.ref.folder}
        keyName={s.ref.key}
        secretId={s.ref.secret_id}
        broken={s.ref.broken}
      />
    );
  if (type === 'file')
    return (
      <FileValue
        secret={s}
        value={v?.kind === 'file' ? v : undefined}
        issue={issue}
        limit={fileSizeLimit}
        onChange={onChange}
      />
    );

  const text = v?.kind === 'text' ? v.value : '';
  const textType = type as TextType;
  const placeholder = s ? tr('保持原值') : tr('值');
  const label = tr('{key} 的值', { key: d.key || tr('新密钥') });
  const set = (next: string) => {
    if (s && next === '' && textType === s.value_type) onChange(null);
    else onChange({ kind: 'text', type: textType, value: next });
  };
  return (
    <div className={styles.stack}>
      {textType === 'multiline' ? (
        <Textarea
          mono
          rows={4}
          className={styles.textarea}
          value={text}
          placeholder={placeholder}
          aria-label={label}
          autoFocus={focus}
          invalid={Boolean(issue)}
          onChange={(e) => set(e.target.value)}
        />
      ) : (
        <Input
          size="inline"
          mono
          value={text}
          placeholder={placeholder}
          aria-label={label}
          autoComplete="off"
          autoFocus={focus}
          invalid={Boolean(issue)}
          onChange={(e) => set(e.target.value)}
        />
      )}
      {issue && <span className={layout.errorText}>{issue.message}</span>}
    </div>
  );
}

function readBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ''));
    r.onerror = () => reject(r.error);
    r.readAsDataURL(file);
  });
}

function FileValue({
  secret: s,
  value,
  issue,
  limit,
  onChange,
}: {
  secret?: Secret;
  value?: { name: string; size: number };
  issue?: RowIssue;
  limit: number;
  onChange: (v: ValueDraft | null) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string>();
  const pick = async (file: File) => {
    if (file.size > limit) {
      setError(tr('文件超过大小上限 {limit}', { limit: bytes(limit) }));
      return;
    }
    setError(undefined);
    onChange({ kind: 'file', data: await readBase64(file), name: file.name, size: file.size });
  };
  const zone = useRef<HTMLDivElement>(null);
  const drag = useFileDrop(zone, (f) => void pick(f));
  const name = value?.name || (s?.value_type === 'file' ? s.file_name : null);
  const size = value?.name ? value.size : s?.value_type === 'file' ? s.size : null;
  const message = error ?? issue?.message;
  return (
    <div ref={zone} className={clsx(styles.stack, styles.drop)} data-drag={drag ?? undefined}>
      <div className={styles.file}>
        {name && <span className={styles.fileName}>{name}</span>}
        {size !== null && name && <span className={layout.muted}>{bytes(size)}</span>}
        <Button
          size="sm"
          variant="secondary"
          icon={<Upload size={13} strokeWidth={2.2} />}
          onClick={() => input.current?.click()}
        >
          {name ? tr('重新选择') : tr('选择文件')}
        </Button>
        <input
          ref={input}
          type="file"
          hidden
          aria-label={tr('选择文件')}
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = '';
            if (f) void pick(f);
          }}
        />
      </div>
      {message && <span className={layout.errorText}>{message}</span>}
    </div>
  );
}
