/**
 * Shared motion helpers. Styles live in CSS; these only measure what CSS
 * cannot know, such as where the pointer was when a dialog was opened.
 */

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
 * A ref for a dialog popup centered in the window: the popup grows out of the
 * control that opened it and shrinks back into it, by putting its
 * transform-origin on that control. Opened from the keyboard shortcut or by
 * the page itself, it grows from its own center.
 */
export function originFromPress(el: HTMLElement | null) {
  if (!el) return;
  const p = recentPress();
  if (!p) return;
  // The popup's untransformed box, centered in the window.
  const left = (window.innerWidth - el.offsetWidth) / 2;
  const top = (window.innerHeight - el.offsetHeight) / 2;
  el.style.transformOrigin = `${Math.round(p.x - left)}px ${Math.round(p.y - top)}px`;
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
