import { tr } from '@/i18n';

/** A key and value read from one line (or one quoted block) of a .env file. */
export interface DotenvEntry {
  /** 1-based line where the entry starts. */
  line: number;
  key: string;
  value: string;
}

export interface DotenvError {
  line: number;
  reason: string;
}

export interface DotenvResult {
  /** One entry per key; a later line with the same key wins. */
  entries: DotenvEntry[];
  errors: DotenvError[];
}

export const keyPattern = /^[A-Za-z_][A-Za-z0-9_]*$/;

/** The error line shown under the import box: 第 6 行无法解析：缺少「=」. */
export function dotenvErrorText(e: DotenvError): string {
  return tr('第 {line} 行无法解析：{reason}', { line: e.line, reason: e.reason });
}

const escapes: Record<string, string> = { n: '\n', r: '\r', t: '\t', '"': '"', '\\': '\\' };

/**
 * Parses .env text: KEY=VALUE lines, an optional `export ` prefix, comments,
 * single, double and backtick quotes (quoted values may span lines; double
 * quotes understand \n, \t, \" and \\), and inline comments after unquoted values.
 */
export function parseDotenv(text: string): DotenvResult {
  const lines = text.replace(/\r\n?/g, '\n').split('\n');
  const byKey = new Map<string, DotenvEntry>();
  const errors: DotenvError[] = [];

  for (let i = 0; i < lines.length; i++) {
    const lineNo = i + 1;
    const raw = (lines[i] ?? '').trim();
    if (!raw || raw.startsWith('#')) continue;

    const body = raw.replace(/^export\s+/, '');
    const eq = body.indexOf('=');
    if (eq < 0) {
      errors.push({ line: lineNo, reason: tr('缺少「=」') });
      continue;
    }
    const key = body.slice(0, eq).trim();
    if (!key) {
      errors.push({ line: lineNo, reason: tr('键名为空') });
      continue;
    }
    if (!keyPattern.test(key)) {
      errors.push({ line: lineNo, reason: tr('键名无效') });
      continue;
    }

    let rest = body.slice(eq + 1).trimStart();
    const quote = rest[0];
    if (quote === '"' || quote === "'" || quote === '`') {
      // Collect lines until the closing quote.
      let content = rest.slice(1);
      let end = findClose(content, quote);
      let j = i;
      while (end < 0 && j + 1 < lines.length) {
        j++;
        content += `\n${lines[j] ?? ''}`;
        end = findClose(content, quote);
      }
      if (end < 0) {
        errors.push({ line: lineNo, reason: tr('引号未闭合') });
        i = j;
        continue;
      }
      let value = content.slice(0, end);
      if (quote === '"') value = value.replace(/\\(.)/g, (m, c: string) => escapes[c] ?? m);
      byKey.delete(key);
      byKey.set(key, { line: lineNo, key, value });
      i = j;
      continue;
    }

    // Unquoted: an inline comment starts at whitespace followed by #.
    const hash = rest.search(/\s#/);
    if (hash >= 0) rest = rest.slice(0, hash);
    byKey.delete(key);
    byKey.set(key, { line: lineNo, key, value: rest.trim() });
  }

  return { entries: [...byKey.values()], errors };
}

/** Index of the closing quote in s, skipping backslash escapes inside double quotes. */
function findClose(s: string, quote: string): number {
  for (let k = 0; k < s.length; k++) {
    const c = s[k];
    if (quote === '"' && c === '\\') {
      k++;
      continue;
    }
    if (c === quote) return k;
  }
  return -1;
}
