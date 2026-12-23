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

/**
 * Opens a dialog out of the control that was pressed: the dialog's panel (the
 * popup's ::before) starts as that control, at its place, with its size, color
 * and corners, and becomes the dialog; closing takes it back. This measures
 * the control for the CSS (ui/Dialog.module.css). A solid button steps aside
 * meanwhile, since it is what became the dialog. Opened from a shortcut or by
 * the page itself, the panel grows from its own center.
 */
function growFromPress(el: HTMLElement): (() => void) | undefined {
  const p = recentPress();
  const control = recentPressTarget()?.closest<HTMLElement>('button, a, [role="menuitem"], [role="option"]');
  if (!p || !control?.isConnected || el.contains(control)) return;
  // The popup's untransformed box, centered in the window.
  const left = (window.innerWidth - el.offsetWidth) / 2;
  const top = 'pinTop' in el.dataset ? el.offsetTop : (window.innerHeight - el.offsetHeight) / 2;
  const r = control.getBoundingClientRect();
  const look = getComputedStyle(control);
  const solid = !/^(transparent|rgba\(\d+, \d+, \d+, 0\))$/.test(look.backgroundColor);
  const px = (n: number) => `${Math.round(n)}px`;
  el.style.setProperty(
    '--from-inset',
    [
      px(r.top - top),
      px(left + el.offsetWidth - r.right),
      px(top + el.offsetHeight - r.bottom),
      px(r.left - left),
    ].join(' '),
  );
  // A pill's radius is given as endless; growing, it would round the panel into an oval.
  const radius = Math.min(Number.parseFloat(look.borderRadius) || 0, r.height / 2);
  el.style.setProperty('--from-radius', px(radius));
  if (solid) el.style.setProperty('--from-color', look.backgroundColor);
  if (!solid || reducedMotion()) return;
  control.dataset.became = '';
  return () => {
    delete control.dataset.became;
  };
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

/** The ref for a centered dialog popup: grows out of its control, follows its content's height. */
export function dialogPopup(el: HTMLElement | null) {
  if (!el) return;
  const back = growFromPress(el);
  const unfollow = followHeight(el, { clip: false });
  return () => {
    back?.();
    unfollow?.();
  };
}
