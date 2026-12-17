import { HttpResponse } from 'msw';
import type { Problem } from '@/api/gen/types.gen';

/**
 * The version of a resource whose editable fields are fields: like the
 * server's, it changes whenever one of them does.
 */
export function versionOf(...fields: unknown[]): string {
  const text = JSON.stringify(fields) ?? '';
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0).toString(16).padStart(8, '0');
}

/**
 * The 409 stale answer for a change made from version given when the
 * resource is now at current; null when the change may go ahead. A change
 * without a version overwrites, as on the server.
 */
export function staleAnswer(given: string | undefined, current: string): Response | null {
  if (!given || given === current) return null;
  const body: Problem = { status: 409, code: 'stale', title: 'stale', errors: [] };
  return HttpResponse.json(body, { status: 409, headers: { 'Content-Type': 'application/problem+json' } });
}
