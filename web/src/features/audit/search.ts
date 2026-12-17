import { isRangeId, type RangeId } from './range';

/** The filter of an audit log, kept in the address. */
export interface AuditSearch {
  actor?: string;
  resource?: string;
  action?: string;
  range?: RangeId;
  /** Custom range, yyyy-MM-dd, both days included. */
  from?: string;
  to?: string;
  /** The cursor of every page after the first, up to the page shown; none on the first page. */
  pages?: string[];
}

const text = (v: unknown) => (typeof v === 'string' && v !== '' ? v : undefined);
const cursors = (v: unknown) =>
  Array.isArray(v) && v.length > 0 && v.every((c) => typeof c === 'string' && c !== '')
    ? (v as string[])
    : undefined;
const day = (v: unknown) => (typeof v === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(v) ? v : undefined);

/** Reads the filter from the address of 审计日志 or 实例审计, dropping what is not valid. */
export function validateAuditSearch(search: Record<string, unknown>): AuditSearch {
  const range = isRangeId(search.range) ? search.range : undefined;
  return {
    actor: text(search.actor),
    resource: text(search.resource),
    action: text(search.action),
    range,
    from: range === 'custom' ? day(search.from) : undefined,
    to: range === 'custom' ? day(search.to) : undefined,
    pages: cursors(search.pages),
  };
}
