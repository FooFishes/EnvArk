import { findMorph, pairMorph } from './morph';
import { recentPressTarget, reducedMotion } from './motion';

/**
 * How the page about to open relates to the one on screen. Each relation is a
 * view transition type; global.css gives each its own movement:
 *
 *   push     a page below this one (a project from the list, a user from 用户,
 *            an organization from 总览)
 *   pop      back up to a page above (the crumbs, the menu, browser back)
 *   tab      another tab of the same frame (环境, 成员与权限, 实例设置);
 *            with forward or backward for the side the tab is on
 *
 * Every type comes with `page`. Anything else (another menu entry, another
 * project) is a section: no view transition, which would hold the page back
 * while it is captured, but a short fade of the new page (arrive). Filters and
 * other search-only changes, and everything under reduced motion, get neither.
 */
export function pageTransitionTypes({
  fromLocation,
  toLocation,
  pathChanged,
}: {
  fromLocation?: { pathname: string };
  toLocation: { pathname: string };
  pathChanged: boolean;
}): string[] | false {
  pairMorph(null);
  arriving = false;
  if (!pathChanged || reducedMotion()) return false;
  const from = trim(decode(fromLocation?.pathname ?? '/'));
  const to = trim(decode(toLocation.pathname));
  const types = relation(from, to);
  if (!types) {
    arriving = true;
    return false;
  }
  // Going in or back out, the item's name and the page title become one another.
  const kind = types[1];
  if (kind === 'push' || kind === 'pop') pairMorph(findMorph(kind, from, to));
  return types;
}

// The page being opened is another section, and has yet to be drawn.
let arriving = false;

/**
 * Lets a page of another section settle in. Call when it is in the document
 * and not yet painted. Panel and top bar stand still; what they hold starts
 * already visible, so nothing blinks, and it takes clicks from the start.
 */
export function arrive() {
  if (!arriving) return;
  arriving = false;
  const page = document.querySelector('[data-page-content]');
  if (!page) return;
  for (const el of page.querySelectorAll('h1, [data-surface] > *'))
    el.animate?.([{ opacity: 0.3 }, { opacity: 1 }], { duration: 160, easing: 'ease-out' });
}

function relation(from: string, to: string): string[] | null {
  const tab = tabDirection(to);
  if (tab) return ['page', 'tab', tab];

  // 总览 is above every organization, though their addresses do not nest.
  if (from === '/' && to.startsWith('/o/')) return ['page', 'push'];
  if (to === '/' && from.startsWith('/o/')) return ['page', 'pop'];
  if (to.startsWith(`${from}/`)) return ['page', 'push'];
  if (from.startsWith(`${to}/`)) return ['page', 'pop'];
  if (section(from) !== section(to)) return null;

  // Within one section: a link or row inside the page leads further in, as
  // 对比环境 or 环境历史 do; otherwise the deeper path decides.
  const pressed = recentPressTarget(2000);
  if (pressed?.closest('[data-page-content]')) return ['page', 'push'];
  const depth = to.split('/').length - from.split('/').length;
  if (depth > 0) return ['page', 'push'];
  if (depth < 0) return ['page', 'pop'];
  return null;
}

const decode = (path: string) => {
  try {
    return decodeURI(path);
  } catch {
    return path;
  }
};

const trim = (path: string) => (path.length > 1 ? path.replace(/\/+$/, '') : path);

/** /o/acme/members/users/bob → members; outside an organization, the first segment. */
function section(path: string) {
  const parts = path.split('/').filter(Boolean);
  return parts[0] === 'o' ? (parts[2] ?? '') : (parts[0] ?? '');
}

/**
 * The tab bar on screen ([data-tabs]) with a tab that opens `to`: forward when
 * that tab comes after the current one, backward when before.
 */
function tabDirection(to: string): 'forward' | 'backward' | null {
  for (const bar of document.querySelectorAll<HTMLElement>('[data-tabs]')) {
    const tabs = [...bar.querySelectorAll<HTMLAnchorElement>('a[href]')];
    const next = tabs.findIndex((a) => trim(new URL(a.href).pathname) === to);
    const current = tabs.findIndex((a) => a.getAttribute('aria-current') === 'page');
    if (next < 0 || current < 0 || next === current) continue;
    return next > current ? 'forward' : 'backward';
  }
  return null;
}
