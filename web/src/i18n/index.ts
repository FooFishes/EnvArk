import { createElement, Fragment, type ReactNode } from 'react';
import type { en } from './en';
import { fill, joinChinese, type Values } from './message';

/*
 * The console's texts in the language the user reads. The Chinese text in the
 * code is the message itself; each other language is a catalog that maps it to
 * a translation (en/). A message without a translation does not type-check.
 *
 * The language is settled before any page code loads (main.tsx) and changing
 * it reloads the page, so tr() is a plain function that also works in
 * constants outside components.
 */

export type Locale = 'zh-CN' | 'en';

/** The languages to choose from, each named in itself. */
export const locales: { id: Locale; name: string }[] = [
  { id: 'zh-CN', name: '简体中文' },
  { id: 'en', name: 'English' },
];

/** Every text of the console, as written in the code. */
export type Message = keyof typeof en;

type Names<M extends string> = M extends `${string}{${infer N}}${infer Rest}` ? N | Names<Rest> : never;
/** `plural` is the number a translation inflects by where the values are elements: {plural, plural, one {…} other {…}}. */
type Args<M extends string, V> = [Names<M>] extends [never]
  ? []
  : [values: Record<Names<M>, V | undefined> & { plural?: number }];

const STORED = 'envark.locale';
/** Set while the language chosen here has not reached the user's account. */
const UNSAVED = 'envark.locale.unsaved';

let locale: Locale = 'zh-CN';
let catalog: Readonly<Record<string, string>> | undefined;

export const currentLocale = (): Locale => locale;

function storedLocale(): Locale | undefined {
  try {
    const v = localStorage.getItem(STORED);
    return locales.find((l) => l.id === v)?.id;
  } catch {
    // Storage can be blocked; the browser's language decides then.
    return undefined;
  }
}

/** The language chosen in this browser, else the first of the browser's languages there is, else English. */
export function preferredLocale(): Locale {
  const stored = storedLocale();
  if (stored) return stored;
  for (const tag of navigator.languages ?? [navigator.language]) {
    if (/^zh\b/i.test(tag)) return 'zh-CN';
    if (/^en\b/i.test(tag)) return 'en';
  }
  return 'en';
}

/** Switches the texts returned from now on; Chinese needs no catalog. */
export async function loadLocale(next: Locale): Promise<void> {
  catalog = next === 'en' ? (await import('./en')).en : undefined;
  locale = next;
  document.documentElement.lang = next;
}

/**
 * Remembers the language in this browser and loads the page again in it. The
 * signed-in user's account learns it after that, see settleLanguage().
 */
export function chooseLocale(next: Locale): void {
  if (next === locale) return;
  try {
    localStorage.setItem(UNSAVED, '1');
    localStorage.setItem(STORED, next);
  } catch {
    // Not remembered, so a reload would change nothing.
    return;
  }
  window.location.reload();
}

/**
 * Brings the language of this browser and of the user's account together. The
 * account decides, so every browser and the user's mails use one language;
 * but a choice just made here, also before login, goes to the account, as
 * does the current language while the account has none. Resolves once the
 * page may be drawn: never when it is loading again in another language.
 */
export async function settleLanguage(
  account: Locale | undefined,
  save: (language: Locale) => Promise<unknown>,
): Promise<void> {
  try {
    const chosenHere = localStorage.getItem(UNSAVED) !== null;
    if (account === locale) {
      localStorage.removeItem(UNSAVED);
    } else if (account && !chosenHere) {
      localStorage.setItem(STORED, account);
      window.location.reload();
      await new Promise(() => {});
    } else {
      await save(locale);
      localStorage.removeItem(UNSAVED);
    }
  } catch {
    // Without storage or the server the page keeps its language; the next page load tries again.
  }
}

/**
 * A message with a note after `||` is told apart from the same Chinese text
 * with another meaning: tr('密钥||kms'). The note is never shown.
 */
function lookup(message: string): string {
  return catalog?.[message] ?? message.replace(/\|\|[a-z-]+$/, '');
}

/** The text of a message, with {name} replaced by the value of that name. */
export function tr<M extends Message>(message: M, ...args: Args<M, string | number>): string {
  const parts = fill(lookup(message), args[0] as Values<string | number> | undefined);
  return catalog ? parts.join('') : joinChinese(parts);
}

/** Like tr(), for messages with elements among the values. */
export function trNode<M extends Message>(message: M, ...args: Args<M, ReactNode>): ReactNode {
  return createElement(Fragment, null, ...fill(lookup(message), args[0] as Values<ReactNode> | undefined));
}
