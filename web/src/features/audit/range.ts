import { addDays, format, isValid, parse, startOfDay, startOfMinute, subDays, subHours } from 'date-fns';
import { tr } from '@/i18n';

export type RangeId = '24h' | '7d' | '30d' | '90d' | 'custom';

export const DEFAULT_RANGE: RangeId = '7d';

export const presets: { id: Exclude<RangeId, 'custom'>; label: string; start: (now: Date) => Date }[] = [
  { id: '24h', label: tr('最近 24 小时'), start: (now) => subHours(now, 24) },
  { id: '7d', label: tr('最近 7 天'), start: (now) => subDays(now, 7) },
  { id: '30d', label: tr('最近 30 天'), start: (now) => subDays(now, 30) },
  { id: '90d', label: tr('最近 90 天'), start: (now) => subDays(now, 90) },
];

export const isRangeId = (v: unknown): v is RangeId => v === 'custom' || presets.some((p) => p.id === v);

const DAY = 'yyyy-MM-dd';

/** A yyyy-MM-dd date as local midnight, or undefined when it is not a date. */
export function parseDay(day: string | undefined): Date | undefined {
  if (!day) return undefined;
  const d = parse(day, DAY, new Date());
  return isValid(d) ? d : undefined;
}

export const formatDay = (d: Date) => format(d, DAY);

export interface ResolvedRange {
  /** Query values: inclusive start, exclusive end (absent means now). */
  from: string;
  to?: string;
  /** The first and last day covered, for the summary. */
  firstDay: Date;
  lastDay: Date;
  label: string;
}

/**
 * Turns the range in the address into query values. Presets count back from
 * `now`, rounded to the minute so the query stays the same while the page is open.
 */
export function resolveRange(
  range: RangeId,
  fromDay: string | undefined,
  toDay: string | undefined,
  now: Date,
): ResolvedRange {
  if (range === 'custom') {
    const first = parseDay(fromDay) ?? startOfDay(subDays(now, 7));
    const last = parseDay(toDay) ?? startOfDay(now);
    const [a, b] = first <= last ? [first, last] : [last, first];
    return {
      from: a.toISOString(),
      to: addDays(b, 1).toISOString(),
      firstDay: a,
      lastDay: b,
      label: tr('自定义'),
    };
  }
  const preset = presets.find((p) => p.id === range) ?? presets[1];
  const end = startOfMinute(now);
  const start = preset ? preset.start(end) : subDays(end, 7);
  return {
    from: start.toISOString(),
    firstDay: start,
    lastDay: end,
    label: preset?.label ?? tr('最近 7 天'),
  };
}

/** 12 月 4 日至 12 月 11 日; the year is written when it is not the current one. */
export function rangeSummary(first: Date, last: Date, now: Date): string {
  const day = (d: Date) =>
    format(d, d.getFullYear() === now.getFullYear() ? tr('M 月 d 日') : tr('yyyy 年 M 月 d 日'));
  const a = day(first);
  const b = day(last);
  return a === b ? a : tr('{a}至 {b}', { a, b });
}
