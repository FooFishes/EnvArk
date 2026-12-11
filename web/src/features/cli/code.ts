/** Letters of a short code: no vowels, so no words can form. */
const ALPHABET = 'BCDFGHJKLMNPQRSTVWXZ';

/**
 * A typed short code in the form the terminal shows, WDJB-MJHT; any case,
 * spaces and hyphens are accepted. Undefined when it cannot be a short code.
 */
export function normalizeCode(input: string): string | undefined {
  const raw = input.toUpperCase().replace(/[\s-]/g, '');
  if (raw.length !== 8 || [...raw].some((c) => !ALPHABET.includes(c))) return undefined;
  return `${raw.slice(0, 4)}-${raw.slice(4)}`;
}

export interface ConfirmSearch {
  code?: string;
}

/** Keeps a code from the link as sent; the server judges it. */
export function validateConfirmSearch(search: Record<string, unknown>): ConfirmSearch {
  const code = typeof search.code === 'string' ? search.code.trim().slice(0, 32) : '';
  return { code: code || undefined };
}
