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
 * while it is captured, but a fade on the live page (leave, arrive). Filters and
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

/*
 * Another section fades through on the live page, so every click counts: from
 * the click on, the old page dims while the new one loads, and the new one
 * takes over at the brightness the old one had reached. Its last bit of
 * growth outlasts the fade, which is what lets it settle instead of flash by.
 * Panel, menu and top bar stand still.
 */
const DIM = 0.25;
const LEAVE_MS = 110;
const FADE_MS = 260;
const SETTLE_MS = 420;
const SETTLE_FROM = 0.98;
const SETTLE_EASE = 'cubic-bezier(0.2, 0, 0, 1)';

// The page being opened is another section, and has yet to be drawn.
let arriving = false;
let leaving: Animation[] = [];

const pageParts = () =>
  [...document.querySelectorAll<HTMLElement>('[data-page-content] :is(h1, [data-surface] > *)')].filter(
    (el) => typeof el.animate === 'function',
  );

/** Starts dimming the page on screen when another section is about to open. */
export function leave({
  fromLocation,
  toLocation,
  pathChanged,
}: {
  fromLocation?: { pathname: string };
  toLocation: { pathname: string };
  pathChanged: boolean;
}) {
  if (!pathChanged || !fromLocation || reducedMotion()) return;
  if (relation(trim(decode(fromLocation.pathname)), trim(decode(toLocation.pathname)))) return;
  // From where the page is: it may still be arriving itself.
  const opacity = pageParts().map((el) => getComputedStyle(el).opacity);
  stay();
  leaving = pageParts().map((el, i) =>
    el.animate([{ opacity: opacity[i] }, { opacity: DIM }], {
      duration: LEAVE_MS,
      easing: 'ease-out',
      fill: 'forwards',
    }),
  );
}

/** Ends the dimming; the page on screen is the one to show after all. */
export function stay() {
  for (const a of leaving) a.cancel();
  leaving = [];
}

/** Lets a page of another section settle in. Call when it is in the document and not yet painted. */
export function arrive() {
  const reached = leaving.map((a) => a.effect?.getComputedTiming().progress ?? 1);
  stay();
  if (!arriving) return;
  arriving = false;
  const from = 1 - (1 - DIM) * (reached[0] ?? 1);
  const parts = pageParts();
  const panels = new Map<Element, DOMRect>();
  const boxes = parts.map((el) => {
    const panel = el.closest('[data-surface]');
    if (!panel) return null;
    const box = panels.get(panel) ?? panel.getBoundingClientRect();
    panels.set(panel, box);
    return { box, at: el.getBoundingClientRect() };
  });
  parts.forEach((el, i) => {
    el.animate([{ opacity: from }, { opacity: 1 }], { duration: FADE_MS, easing: 'ease-out' });
    const b = boxes[i];
    if (!b) return;
    // Everything in a panel grows as one, from the middle of its top edge.
    const transformOrigin = `${b.box.left + b.box.width / 2 - b.at.left}px ${b.box.top - b.at.top}px`;
    el.animate(
      [
        { scale: SETTLE_FROM, transformOrigin },
        { scale: 1, transformOrigin },
      ],
      { duration: SETTLE_MS, easing: SETTLE_EASE },
    );
  });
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

  // The back button leads out, whatever the addresses say.
  const pressed = recentPressTarget(2000);
  if (pressed?.closest('[data-back]')) return ['page', 'pop'];

  // Within one section: a link or row inside the page leads further in, as
  // 对比环境 or 环境历史 do; otherwise the deeper path decides.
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
