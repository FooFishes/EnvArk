import { keepPreviousData, queryOptions, useMutation, useQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { format } from 'date-fns';
import { CalendarRange, ChevronDown, Download } from 'lucide-react';
import {
  type ButtonHTMLAttributes,
  Fragment,
  type ReactNode,
  useEffect,
  useEffectEvent,
  useId,
  useState,
} from 'react';
import {
  listAuditEventsQueryKey,
  listInstanceAuditEventsQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import {
  exportAuditEvents,
  exportInstanceAuditEvents,
  listAuditEvents,
  listInstanceAuditEvents,
} from '@/api/gen/sdk.gen';
import type { EventView, ExportAuditEventsData, ListAuditEventsData } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTimeSeconds, EMPTY } from '@/lib/format';
import { Button, IconButton, Input, layout, Menu, MenuItem, MenuSeparator, Reveal, Tag } from '@/ui';
import styles from './AuditLog.module.css';
import {
  actionLabel,
  actorTypeLabels,
  type DetailRow,
  detailRows,
  resourceTypeLabel,
  resultLabels,
} from './labels';
import { DEFAULT_RANGE, formatDay, presets, rangeSummary, resolveRange } from './range';
import type { AuditSearch } from './search';

export type { AuditSearch } from './search';

/** Events per page. */
export const PAGE_SIZE = 50;

/** Whose log: an organization's 审计日志, or the instance's 实例审计. */
export type AuditScope = { kind: 'org'; org: string } | { kind: 'instance' };

interface AuditEventsProps {
  scope: AuditScope;
  search: AuditSearch;
  onSearchChange: (next: Partial<AuditSearch>) => void;
  /** When the page was loaded, if its events were loaded ahead. */
  openedAt?: Date;
}

type EventsQuery = NonNullable<ListAuditEventsData['query']>;

/** One page of the scope's log, cached under the generated keys of the two operations. */
function eventsOptions(scope: AuditScope, query: EventsQuery) {
  return queryOptions({
    queryKey:
      scope.kind === 'org'
        ? listAuditEventsQueryKey({ path: { org: scope.org }, query })
        : listInstanceAuditEventsQueryKey({ query }),
    queryFn: async ({ signal }) => {
      const { data } =
        scope.kind === 'org'
          ? await listAuditEvents({ path: { org: scope.org }, query, signal, throwOnError: true })
          : await listInstanceAuditEvents({ query, signal, throwOnError: true });
      return data;
    },
  });
}

function filtersOf(search: AuditSearch, now: Date) {
  const { from, to } = resolveRange(search.range ?? DEFAULT_RANGE, search.from, search.to, now);
  return { actor: search.actor, resource: search.resource, action: search.action, from, to };
}

/** The page of events the address names, for a range that ends at `now`. */
export function pageEventsOptions(scope: AuditScope, search: AuditSearch, now: Date) {
  return eventsOptions(scope, {
    ...filtersOf(search, now),
    cursor: search.pages?.at(-1),
    limit: PAGE_SIZE,
  });
}

function exportEvents(scope: AuditScope, query: NonNullable<ExportAuditEventsData['query']>) {
  const options = { query, parseAs: 'blob', throwOnError: true } as const;
  return scope.kind === 'org'
    ? exportAuditEvents({ ...options, path: { org: scope.org } })
    : exportInstanceAuditEvents(options);
}

/** 审计日志: filter, read and export the organization's audit events, in an island of its own. */
export function AuditLog({ org, ...rest }: Omit<AuditEventsProps, 'scope'> & { org: string }) {
  return (
    <section className={`${layout.island} ${styles.island}`} aria-label={tr('审计日志')} data-surface>
      <AuditEvents scope={{ kind: 'org', org }} {...rest} />
    </section>
  );
}

/**
 * The filter bar, events and pages of an audit log, for an island or the
 * frame of 实例设置 to hold.
 */
export function AuditEvents({ scope, search, openedAt, onSearchChange: changeSearch }: AuditEventsProps) {
  // Another filter starts again from the first page.
  const onSearchChange = (next: Partial<AuditSearch>) => changeSearch({ ...next, pages: undefined });
  const [now, setNow] = useState(() => openedAt ?? new Date());
  const range = search.range ?? DEFAULT_RANGE;
  const resolved = resolveRange(range, search.from, search.to, now);
  const filters = filtersOf(search, now);

  // Cursor paging, kept in the address: the cursor of every page after the first.
  const stack = search.pages ?? [];
  const setPages = (pages: string[]) => changeSearch({ pages: pages.length > 0 ? pages : undefined });
  const page = stack.length + 1;

  const query = useQuery({
    ...pageEventsOptions(scope, search, now),
    placeholderData: keepPreviousData,
  });
  const events = query.data?.events ?? [];
  const nextCursor = query.data?.next_cursor ?? null;

  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set());
  const toggle = (id: string) =>
    setExpanded((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  const download = useMutation({
    mutationFn: async () => {
      const res = await exportEvents(scope, filters);
      saveFile(res.data as unknown as Blob, fileName(res.response.headers.get('Content-Disposition')));
    },
  });

  const filtered = Boolean(search.actor || search.resource || search.action);

  return (
    <>
      <search className={styles.filters} aria-label={tr('筛选日志')}>
        <TextFilter
          label={tr('操作人')}
          placeholder={tr('操作人')}
          value={search.actor ?? ''}
          className={styles.actor}
          onCommit={(v) => onSearchChange({ actor: v || undefined })}
        />
        <TextFilter
          label={tr('资源')}
          placeholder={tr('资源路径或名称')}
          value={search.resource ?? ''}
          className={styles.resourceInput}
          onCommit={(v) => onSearchChange({ resource: v || undefined })}
        />
        <Menu
          trigger={
            <SelectButton label={tr('操作类型')}>
              {search.action ? actionLabel(search.action) : tr('全部操作类型')}
            </SelectButton>
          }
        >
          <MenuItem current={!search.action} onClick={() => onSearchChange({ action: undefined })}>
            {tr('全部操作类型')}
          </MenuItem>
          <MenuSeparator />
          {(query.data?.actions ?? []).map((a) => (
            <MenuItem key={a} current={a === search.action} onClick={() => onSearchChange({ action: a })}>
              {actionLabel(a)}
            </MenuItem>
          ))}
        </Menu>
        <Menu
          trigger={
            <SelectButton
              label={tr('时间范围')}
              icon={<CalendarRange size={15} strokeWidth={2.2} aria-hidden />}
            >
              {resolved.label}
            </SelectButton>
          }
        >
          {presets.map((p) => (
            <MenuItem
              key={p.id}
              current={range === p.id}
              onClick={() => {
                setNow(new Date());
                onSearchChange({
                  range: p.id === DEFAULT_RANGE ? undefined : p.id,
                  from: undefined,
                  to: undefined,
                });
              }}
            >
              {p.label}
            </MenuItem>
          ))}
          <MenuSeparator />
          <MenuItem
            current={range === 'custom'}
            onClick={() =>
              onSearchChange({
                range: 'custom',
                from: formatDay(resolved.firstDay),
                to: formatDay(resolved.lastDay),
              })
            }
          >
            {tr('自定义')}
          </MenuItem>
        </Menu>
        {range === 'custom' ? (
          <span className={styles.days}>
            <DayInput
              label={tr('开始日期')}
              value={formatDay(resolved.firstDay)}
              max={formatDay(resolved.lastDay)}
              onChange={(from) => onSearchChange({ from })}
            />
            <span className={styles.meta}>{tr('至')}</span>
            <DayInput
              label={tr('结束日期')}
              value={formatDay(resolved.lastDay)}
              min={formatDay(resolved.firstDay)}
              onChange={(to) => onSearchChange({ to })}
            />
          </span>
        ) : (
          <span className={styles.meta}>{rangeSummary(resolved.firstDay, resolved.lastDay, now)}</span>
        )}
        <span className={layout.spacer} />
        {download.error && (
          <span role="alert" className={layout.errorText}>
            {errorMessage(download.error)}
          </span>
        )}
        <Button
          variant="primary"
          icon={<Download size={15} strokeWidth={2.2} aria-hidden />}
          pending={download.isPending}
          onClick={() => download.mutate()}
        >
          {tr('导出')}
        </Button>
      </search>
      <div className={layout.scroll}>
        <table className={`${layout.table} ${styles.table}`} aria-busy={query.isFetching || undefined}>
          <thead>
            <tr>
              <th scope="col" className={styles.colTime}>
                {tr('时间')}
              </th>
              <th scope="col" className={styles.colActor}>
                {tr('操作人')}
              </th>
              <th scope="col" className={styles.colAction}>
                {tr('操作类型')}
              </th>
              <th scope="col" className={styles.colResource}>
                {tr('资源')}
              </th>
              <th scope="col" className={styles.colResult}>
                {tr('结果')}
              </th>
              <th scope="col" className={styles.colToggle}>
                <span className="sr-only">{tr('详情')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {events.map((ev) => (
              <EventRows key={ev.id} event={ev} open={expanded.has(ev.id)} onToggle={() => toggle(ev.id)} />
            ))}
            {events.length === 0 && !query.isPending && (
              <tr>
                <td colSpan={6} className={styles.none}>
                  {query.error ? errorMessage(query.error) : filtered ? tr('没有匹配的日志') : tr('暂无日志')}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      {(page > 1 || nextCursor) && (
        <div className={styles.pager}>
          <span>{tr('第 {page} 页', { page })}</span>
          <span className={layout.spacer} />
          <Button size="sm" disabled={page <= 1} onClick={() => setPages(stack.slice(0, -1))}>
            {tr('上一页')}
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={!nextCursor || query.isPlaceholderData}
            onClick={() => nextCursor && setPages([...stack, nextCursor])}
          >
            {tr('下一页')}
          </Button>
        </div>
      )}
    </>
  );
}

function EventRows({ event: ev, open, onToggle }: { event: EventView; open: boolean; onToggle: () => void }) {
  const detailId = useId();
  // The row of details stays until it has folded away.
  const [kept, setKept] = useState(open);
  if (open && !kept) setKept(true);
  const type = resourceTypeLabel(ev.resource_type);
  return (
    <Fragment>
      <tr className={clsx(layout.rowLink, open && styles.open)} onClick={onToggle}>
        <td className={styles.time}>{shortTime(ev.at)}</td>
        <td>
          <Actor event={ev} />
        </td>
        <td>{actionLabel(ev.action)}</td>
        <th scope="row" className={styles.resource}>
          {type && <span className={styles.meta}>{type}</span>}
          <span className={layout.mono}>{ev.resource || EMPTY}</span>
        </th>
        <td>
          {ev.result === 'success' ? (
            <span className={styles.ok}>{resultLabels.success}</span>
          ) : (
            <Tag variant="danger">{resultLabels[ev.result]}</Tag>
          )}
        </td>
        <td className={styles.toggleCell}>
          <IconButton
            size="sm"
            label={open ? tr('收起详情') : tr('展开详情')}
            aria-expanded={open}
            aria-controls={open ? detailId : undefined}
            onClick={(e) => {
              e.stopPropagation();
              onToggle();
            }}
          >
            <ChevronDown size={15} strokeWidth={2.2} className={styles.chevron} aria-hidden />
          </IconButton>
        </td>
      </tr>
      <tr id={detailId} hidden={!open && !kept} className={clsx(styles.detail, open && styles.detailOpen)}>
        <td colSpan={6}>
          <Reveal show={open} onClosed={() => setKept(false)}>
            <dl className={styles.attrs}>
              {eventAttributes(ev).map((row) => (
                <div key={row.label} className={styles.attr}>
                  <dt>{row.label}</dt>
                  <dd className={row.mono ? layout.mono : undefined}>{row.value}</dd>
                </div>
              ))}
            </dl>
          </Reveal>
        </td>
      </tr>
    </Fragment>
  );
}

function Actor({ event: ev }: { event: EventView }) {
  if (ev.actor_type === 'system') return <span className={layout.muted}>{actorTypeLabels.system}</span>;
  if (ev.actor_type === 'machine')
    return (
      <>
        <span className={layout.mono}>{ev.actor}</span>
        <span className={styles.actorType}>{actorTypeLabels.machine}</span>
      </>
    );
  return <>{ev.actor || EMPTY}</>;
}

/** Offset of the browser's time zone: UTC+8, UTC-3:30. */
function utcOffset(at: Date): string {
  const minutes = -at.getTimezoneOffset();
  const sign = minutes < 0 ? '-' : '+';
  const h = Math.floor(Math.abs(minutes) / 60);
  const m = Math.abs(minutes) % 60;
  return `UTC${sign}${h}${m ? `:${String(m).padStart(2, '0')}` : ''}`;
}

function eventAttributes(ev: EventView): DetailRow[] {
  return [
    { label: tr('完整时间'), value: `${dateTimeSeconds(ev.at)} ${utcOffset(new Date(ev.at))}`, mono: true },
    { label: tr('操作人类型'), value: actorTypeLabels[ev.actor_type] },
    { label: tr('来源 IP'), value: ev.ip || EMPTY, mono: Boolean(ev.ip) },
    ...detailRows(ev.detail, ev.action),
  ];
}

/** 12 月 11 日 14:38:12; the year is written when it is not the current one. */
function shortTime(iso: string): string {
  const t = new Date(iso);
  return format(
    t,
    t.getFullYear() === new Date().getFullYear()
      ? tr('M 月 d 日 HH:mm:ss')
      : tr('yyyy 年 M 月 d 日 HH:mm:ss'),
  );
}

function fileName(disposition: string | null): string {
  const m = disposition?.match(/filename\*?=(?:UTF-8'')?"?([^";]+)"?/i);
  return m?.[1] ? decodeURIComponent(m[1]) : `envark-audit-${format(new Date(), 'yyyyMMdd')}.csv`;
}

function saveFile(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

/** A select-style button that opens a menu. */
function SelectButton({
  label,
  icon,
  children,
  ...rest
}: { label: string; icon?: ReactNode; children: ReactNode } & ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button
      type="button"
      className={styles.select}
      aria-label={tr('{label}：{text}', { label, text: String(children) })}
      {...rest}
    >
      {icon}
      <span className={styles.selectText}>{children}</span>
      <ChevronDown size={14} strokeWidth={2.2} aria-hidden />
    </button>
  );
}

/** A text filter that applies shortly after typing stops. */
function TextFilter({
  label,
  placeholder,
  value,
  className,
  onCommit,
}: {
  label: string;
  placeholder: string;
  value: string;
  className?: string;
  onCommit: (value: string) => void;
}) {
  const id = useId();
  const [text, setText] = useState(value);
  const commit = useEffectEvent((v: string) => onCommit(v.trim()));
  useEffect(() => {
    if (text.trim() === value) return;
    const t = setTimeout(() => commit(text), 300);
    return () => clearTimeout(t);
  }, [text, value]);
  return (
    <>
      <label className="sr-only" htmlFor={id}>
        {label}
      </label>
      <Input
        id={id}
        className={className}
        placeholder={placeholder}
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
    </>
  );
}

function DayInput({
  label,
  value,
  min,
  max,
  onChange,
}: {
  label: string;
  value: string;
  min?: string;
  max?: string;
  onChange: (day: string) => void;
}) {
  const id = useId();
  return (
    <>
      <label className="sr-only" htmlFor={id}>
        {label}
      </label>
      <Input
        id={id}
        type="date"
        mono
        className={styles.day}
        value={value}
        min={min}
        max={max}
        onChange={(e) => e.target.value && onChange(e.target.value)}
      />
    </>
  );
}
