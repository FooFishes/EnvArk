import type { RouterHistory } from '@tanstack/react-router';

/**
 * The pages behind the one on screen, by their place in the tab's history, so
 * that the top bar's back button can return to where the user came from, in
 * the state they left it: a filtered list stays filtered. The browser does not
 * tell what its history holds, so it is written down here, per tab.
 */
const KEY = 'envark.trail';

type Trail = Record<string, string>;

const read = (): Trail => {
  try {
    return JSON.parse(sessionStorage.getItem(KEY) ?? '{}') as Trail;
  } catch {
    return {};
  }
};

const place = (history: RouterHistory) => history.location.state.__TSR_index;

/** Keeps the trail while the user moves around. Call once, with the router's history. */
export function followTrail(history: RouterHistory) {
  const note = (pushed: boolean) => {
    const at = place(history);
    const trail = Object.fromEntries(
      Object.entries(read()).filter(([i]) => !pushed || Number(i) < at),
    ) as Trail;
    trail[at] = history.location.pathname;
    try {
      sessionStorage.setItem(KEY, JSON.stringify(trail));
    } catch {
      // Without storage, back leads to the page above.
    }
  };
  note(false);
  return history.subscribe(({ action }) => note(action.type === 'PUSH'));
}

/** Pages one goes back to: those of the console, except the forms that create something. */
const returnable = (path: string) => /^\/(o\/.*|profile\/?)?$/.test(path) && !path.endsWith('/new');

/**
 * How many steps back in the history the user was last outside of `page` and
 * what lies under it, such as a project's environments; null when they came
 * straight here, from a link or a bookmark.
 */
export function stepsOut(history: RouterHistory, page: string): number | null {
  const trail = read();
  const at = place(history);
  for (let i = at - 1; i >= 0; i--) {
    const path = trail[i];
    if (path === undefined) return null;
    if (returnable(path) && path !== page && !path.startsWith(`${page}/`)) return at - i;
  }
  return null;
}
