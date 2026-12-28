/**
 * Shared motion helpers. Styles live in CSS; these only measure what CSS
 * cannot know, such as where the pointer was when a dialog was opened.
 */

import { flushSync } from 'react-dom';

/** True while the user asks for less motion; checked at the moment of use. */
export function reducedMotion() {
  return globalThis.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
}

// The last press: a pointer down, or Enter or Space on a focused control.
let press: { x: number; y: number; at: number; target: Element | null } | null = null;

if (typeof document !== 'undefined') {
  document.addEventListener(
    'pointerdown',
    (e) => {
      press = {
        x: e.clientX,
        y: e.clientY,
        at: performance.now(),
        target: e.target instanceof Element ? e.target : null,
      };
    },
    { capture: true, passive: true },
  );
  document.addEventListener(
    'keydown',
    (e) => {
      if (e.key !== 'Enter' && e.key !== ' ') return;
      const el = document.activeElement;
      if (!(el instanceof HTMLElement) || el === document.body) return;
      const r = el.getBoundingClientRect();
      press = { x: r.left + r.width / 2, y: r.top + r.height / 2, at: performance.now(), target: el };
    },
    { capture: true },
  );
}

/** Where the user just pressed, if it was within the last moment; otherwise null. */
export function recentPress(within = 800) {
  if (!press || performance.now() - press.at > within) return null;
  return { x: press.x, y: press.y };
}

/** The element the user just pressed, if it was within the last moment. */
export function recentPressTarget(within = 800) {
  if (!press || performance.now() - press.at > within) return null;
  return press.target;
}

/** How far a dialog travels when it opens, at most, in pixels. */
const DIALOG_TRAVEL = 40;

/**
 * Lets a dialog come from the side of the control that was pressed: a tenth of
 * the way between them, and never far, so that it is read as one thing
 * arriving and not as something flying across the page. This measures the
 * direction for the CSS (ui/Dialog.module.css). Opened from a shortcut or by
 * the page itself, the dialog grows in place.
 */
function comeFromPress(el: HTMLElement) {
  const p = recentPress();
  if (!p) return;
  // The popup's untransformed box, centered in the window.
  const top = 'pinTop' in el.dataset ? el.offsetTop : (window.innerHeight - el.offsetHeight) / 2;
  const x = p.x - window.innerWidth / 2;
  const y = p.y - (top + el.offsetHeight / 2);
  const share = Math.min(0.1, DIALOG_TRAVEL / (Math.hypot(x, y) || 1));
  el.style.setProperty('--from-x', `${Math.round(x * share)}px`);
  el.style.setProperty('--from-y', `${Math.round(y * share)}px`);
}

/**
 * A spring token (`--spring-smooth`, …) as WAAPI timing. Under reduced motion
 * the tokens are 1ms, so script-driven motion follows the same switch as CSS.
 */
export function springTiming(token: string): { duration: number; easing: string } {
  const value = getComputedStyle(document.documentElement)
    .getPropertyValue(token)
    .replace(/\s+/g, ' ')
    .trim();
  const m = /^([\d.]+)ms (.+)$/.exec(value);
  return m?.[2] ? { duration: Number(m[1]), easing: m[2] } : { duration: 0, easing: 'linear' };
}

/**
 * A ref (with cleanup) for a box whose content changes height while it is on
 * screen, such as a dialog: the box eases to its new height instead of
 * jumping. The box is clipped only while it moves, and carries
 * data-following meanwhile, so a part of it can give way to keep a footer on
 * its bottom edge; with `clip` false that part does all the clipping.
 */
export function followHeight(el: HTMLElement | null, { clip = true }: { clip?: boolean } = {}) {
  if (!el || typeof ResizeObserver === 'undefined') return;
  let height = -1;
  let moving: Animation | null = null;
  const observer = new ResizeObserver(() => {
    if (moving) return;
    const next = el.offsetHeight;
    const was = height;
    height = next;
    // A view transition already moves the box (swapInPlace).
    if (was < 0 || Math.abs(next - was) < 2 || inViewTransition()) return;
    // A part inside opens or closes by height on its own (ui/Reveal): the box
    // grows with it frame by frame. Easing as well would hold it back, then jump.
    if (el.querySelector('[data-reveal]:not([data-settled])')) return;
    const overflow = el.style.overflow;
    if (clip) el.style.overflow = 'clip';
    el.dataset.following = '';
    moving = el.animate([{ height: `${was}px` }, { height: `${next}px` }], springTiming('--spring-smooth'));
    const settle = () => {
      moving = null;
      el.style.overflow = overflow;
      delete el.dataset.following;
      height = el.offsetHeight;
    };
    moving.onfinish = settle;
    moving.oncancel = settle;
  });
  observer.observe(el);
  return () => observer.disconnect();
}

function inViewTransition() {
  try {
    return document.documentElement.matches(':active-view-transition');
  } catch {
    return false;
  }
}

/**
 * Marks <html> with data-vt-new from the moment a view transition starts its
 * update until it ends. The old picture is taken, and shown for a frame,
 * before that: a style meant for the new picture alone (a panel whose
 * background the transition draws) must wait for the mark, or the panel goes
 * without its background for that frame. Call once, before any transition.
 */
export function markViewTransitionUpdates() {
  if (typeof document === 'undefined' || typeof document.startViewTransition !== 'function') return;
  const start = document.startViewTransition.bind(document);
  const root = document.documentElement;
  let current: ViewTransition | null = null;
  const marked =
    (update: ViewTransitionUpdateCallback | null | undefined): ViewTransitionUpdateCallback =>
    () => {
      root.dataset.vtNew = '';
      return update?.();
    };
  document.startViewTransition = ((arg?: ViewTransitionUpdateCallback | StartViewTransitionOptions) => {
    // A transition started meanwhile skips the one before; its old picture is of the page as it is.
    delete root.dataset.vtNew;
    const transition =
      typeof arg === 'object' && arg !== null
        ? start({ ...arg, update: marked(arg.update) })
        : start(marked(arg));
    current = transition;
    void transition.finished.finally(() => {
      if (current === transition) delete root.dataset.vtNew;
    });
    return transition;
  }) as typeof document.startViewTransition;
}

/**
 * Replaces what a panel shows in place, such as the step of a flow, as a view
 * transition of type `swap` with the direction the user goes (forward or
 * backward): the panel glides to its new size while its content moves, as tab
 * content does (global.css). The page says which parts take part
 * (features/entry/entry.module.css).
 * Without view transition types, or under reduced motion, it just updates.
 */
export function swapInPlace(update: () => void, direction: 'forward' | 'backward') {
  if (reducedMotion() || !transitionTypes()) {
    update();
    return;
  }
  document.startViewTransition({ update: () => flushSync(update), types: ['swap', direction] });
}

const transitionTypes = () =>
  typeof document !== 'undefined' &&
  typeof document.startViewTransition === 'function' &&
  typeof ViewTransition !== 'undefined' &&
  'types' in ViewTransition.prototype;

/**
 * A ref (with cleanup) for an inline box whose width changes by a step, such
 * as a field that widens when chosen: the box eases to its new width instead
 * of jumping, without overshooting it. Changes of a few pixels, such as a
 * typed character, follow at once, unless the box's data-state changed with
 * them (waiting to chosen): that always glides. The box is clipped while it moves; a
 * change it could not see meanwhile (its width was held) is followed on from
 * where it stopped.
 */
export function followWidth(el: HTMLElement | null) {
  if (!el || typeof ResizeObserver === 'undefined') return;
  let width = -1;
  let moving: Animation | null = null;
  let state = el.dataset.state;
  const overflow = el.style.overflow;
  const glide = (from: number, to: number) => {
    el.style.overflow = 'clip';
    moving = el.animate([{ width: `${from}px` }, { width: `${to}px` }], springTiming('--spring-smooth'));
    moving.onfinish = () => {
      moving = null;
      width = el.offsetWidth;
      if (Math.abs(width - to) >= 12) glide(to, width);
      else el.style.overflow = overflow;
    };
    moving.oncancel = () => {
      moving = null;
      el.style.overflow = overflow;
      width = el.offsetWidth;
    };
  };
  const observer = new ResizeObserver(() => {
    if (moving) return;
    const next = el.offsetWidth;
    const was = width;
    width = next;
    const changed = el.dataset.state !== state;
    state = el.dataset.state;
    if (was < 0 || Math.abs(next - was) < (changed ? 1 : 12) || reducedMotion()) return;
    glide(was, next);
  });
  observer.observe(el);
  return () => observer.disconnect();
}

/** The ref for a centered dialog popup: comes from its control's side, follows its content's height. */
export function dialogPopup(el: HTMLElement | null) {
  if (!el) return;
  comeFromPress(el);
  return followHeight(el, { clip: false });
}
