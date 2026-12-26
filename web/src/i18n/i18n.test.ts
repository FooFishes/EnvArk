import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { parseSync } from 'vite';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { en } from './en';
import { currentLocale, loadLocale, preferredLocale, tr } from './index';
import { fill, valueNames } from './message';

afterEach(async () => {
  localStorage.removeItem('envark.locale');
  vi.restoreAllMocks();
  await loadLocale('zh-CN');
});

describe('choosing the language', () => {
  const browser = (...tags: string[]) => vi.spyOn(navigator, 'languages', 'get').mockReturnValue(tags);

  it('follows the browser until one is chosen', () => {
    browser('fr-FR', 'zh-TW', 'en-US');
    expect(preferredLocale()).toBe('zh-CN');
    browser('en-GB', 'zh-CN');
    expect(preferredLocale()).toBe('en');
    browser('fr-FR');
    expect(preferredLocale()).toBe('en');
    localStorage.setItem('envark.locale', 'zh-CN');
    expect(preferredLocale()).toBe('zh-CN');
  });

  it('ignores a stored language there is not', () => {
    browser('zh-CN');
    localStorage.setItem('envark.locale', 'xx');
    expect(preferredLocale()).toBe('zh-CN');
  });

  it('returns the texts of the loaded language and marks the page with it', async () => {
    expect(tr('{keys} 个密钥', { keys: 1 })).toBe('1 个密钥');
    await loadLocale('en');
    expect(currentLocale()).toBe('en');
    expect(document.documentElement.lang).toBe('en');
    expect(tr('{keys} 个密钥', { keys: 1 })).toBe('1 secret');
    expect(tr('{keys} 个密钥', { keys: 2 })).toBe('2 secrets');
  });
});

describe('messages', () => {
  it('fills in values, plural forms and the number itself', () => {
    const message = '{n, plural, one {this key} other {these # keys}} of {name}';
    expect(fill<string | number>(message, { n: 1, name: 'prod' }).join('')).toBe('this key of prod');
    expect(fill<string | number>(message, { n: 3, name: 'prod' }).join('')).toBe('these 3 keys of prod');
    expect(valueNames(message)).toEqual(['n', 'name']);
  });

  it('spaces Chinese from Latin names, and never shows the note that tells messages apart', () => {
    expect(tr('已收回{name}的路径策略', { name: 'bob' })).toBe('已收回 bob 的路径策略');
    expect(tr('已收回{name}的路径策略', { name: '后端组' })).toBe('已收回后端组的路径策略');
    expect(tr('密钥||one')).toBe('密钥');
  });
});

/** Everything written in Chinese, and every message passed to tr() or trNode(), in the console's own code. */
function readSources() {
  const root = join(import.meta.dirname, '..');
  const files = readdirSync(root, { recursive: true, encoding: 'utf8' })
    .map((f) => f.replaceAll('\\', '/'))
    .filter((f) => /\.tsx?$/.test(f) && !/\.test\.|\.gen\.|^(mocks|test|i18n|api\/gen)\//.test(f));
  const used = new Set<string>();
  const loose: string[] = [];
  for (const file of files) {
    // The recovery kit is written by the server, in Chinese for every language.
    const kit = file === 'features/entry/restore.ts';
    const visit = (node: unknown, message = false): void => {
      if (Array.isArray(node)) {
        for (const n of node) visit(n);
        return;
      }
      if (typeof node !== 'object' || node === null) return;
      const n = node as Record<string, unknown> & { type?: string };
      const text =
        n.type === 'Literal' || n.type === 'JSXText'
          ? n.value
          : n.type === 'TemplateElement'
            ? (n.value as { cooked?: string }).cooked
            : undefined;
      if (typeof text === 'string') {
        if (message) used.add(text);
        else if (!kit && /[\p{Script=Han}\u3000-\u303f\uff00-\uffef]/u.test(text))
          loose.push(`${file}: ${text.trim()}`);
        return;
      }
      const callee = n.type === 'CallExpression' ? (n.callee as { name?: string }).name : undefined;
      if (callee === 'tr' || callee === 'trNode') {
        const [first, ...rest] = n.arguments as unknown[];
        visit(first, true);
        visit(rest);
        return;
      }
      for (const v of Object.values(n)) visit(v);
    };
    visit(parseSync(file, readFileSync(join(root, file), 'utf8')).program);
  }
  return { used, loose };
}

describe('the catalog', () => {
  const { used, loose } = readSources();

  it('holds every text of the console: none is written outside tr()', () => {
    expect(loose).toEqual([]);
  });

  it('has no translation left over', () => {
    expect(Object.keys(en).filter((m) => !used.has(m))).toEqual([]);
  });

  it('uses only the values its messages have', () => {
    const wrong = Object.entries(en).filter(([message, text]) => {
      const names = valueNames(message);
      return valueNames(text).some((n) => n !== 'plural' && !names.includes(n));
    });
    expect(wrong).toEqual([]);
  });

  it('is written in English', () => {
    expect(
      Object.values(en).filter((text) => /[\p{Script=Han}\u3000-\u303f\uff00-\uffef]/u.test(text)),
    ).toEqual([]);
  });
});
