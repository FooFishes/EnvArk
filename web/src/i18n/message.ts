/** A value that is undefined leaves nothing in its place. */
export type Values<V> = Readonly<Record<string, V | undefined>>;

/** {name}, or {name, plural, one {secret} other {secrets}} as in ICU messages; # in either form is the number. */
const PLACEHOLDER = /\{(\w+)(?:, plural, one \{([^{}]*)\} other \{([^{}]*)\})?\}/g;

/** The names of the values a message uses. */
export function valueNames(message: string): string[] {
  return [...new Set([...message.matchAll(PLACEHOLDER)].map((m) => m[1] ?? ''))];
}

/** Splits a message into its texts and the values between them. */
export function fill<V>(message: string, values: Values<V> = {}): (string | V)[] {
  const parts: (string | V)[] = [];
  let end = 0;
  for (const m of message.matchAll(PLACEHOLDER)) {
    const [whole, name = '', one, other] = m;
    if (m.index > end) parts.push(message.slice(end, m.index));
    const value = values[name];
    if (other !== undefined)
      parts.push((Number(value) === 1 ? (one ?? other) : other).replaceAll('#', String(value)));
    else if (value !== undefined) parts.push(value);
    end = m.index + whole.length;
  }
  if (end < message.length) parts.push(message.slice(end));
  return parts;
}

const HAN = /[㐀-鿿]/;
const LATIN = /[A-Za-z0-9_./*:@-]/;

/**
 * Joins the pieces of a Chinese text, with a half-width space wherever a
 * Chinese character meets a Latin letter, a digit or a path: a name can be
 * either, so 已收回{name}的路径策略 is written without spaces.
 */
export function joinChinese(parts: (string | number)[]): string {
  let out = '';
  for (const raw of parts) {
    const part = String(raw);
    const left = out.at(-1) ?? '';
    const right = part[0] ?? '';
    const apart = (HAN.test(left) && LATIN.test(right)) || (LATIN.test(left) && HAN.test(right));
    out += apart ? ` ${part}` : part;
  }
  return out;
}
