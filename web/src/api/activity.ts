/**
 * When the user last touched the page. Requests sent after a minute without
 * input, such as polls, carry the idle header, so that they do not keep the
 * session alive and the idle logout still happens.
 */
const IDLE_AFTER = 60_000;
export const IDLE_HEADER = 'X-Envark-Idle';

let lastInput = Date.now();

const touch = () => {
  lastInput = Date.now();
};

if (typeof window !== 'undefined') {
  for (const ev of ['pointerdown', 'keydown', 'wheel', 'touchstart'] as const) {
    window.addEventListener(ev, touch, { capture: true, passive: true });
  }
}

/** Whether the user has been away long enough for requests to count as idle. */
export function userIdle(now = Date.now()): boolean {
  return now - lastInput > IDLE_AFTER || (typeof document !== 'undefined' && document.hidden);
}

/** For tests: pretend the last input was at. */
export function setLastInput(at: number) {
  lastInput = at;
}
