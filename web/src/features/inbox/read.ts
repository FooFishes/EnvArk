import { useCallback, useSyncExternalStore } from 'react';

/*
 * Which notifications the user has read, by their ids, in this browser. The
 * bell and the page show the same marks, so both listen for changes.
 */

const KEEP = 500;
const listeners = new Set<() => void>();
/** Marks of this visit, for browsers that block storage. */
const memory = new Map<string, string>();

const storageKey = (org: string, user: string) => `envark.inbox.read.${org}.${user}`;

function load(key: string): string {
  try {
    return localStorage.getItem(key) ?? '[]';
  } catch {
    return memory.get(key) ?? '[]';
  }
}

function parse(text: string): string[] {
  try {
    const ids: unknown = JSON.parse(text);
    return Array.isArray(ids) ? ids.filter((id) => typeof id === 'string') : [];
  } catch {
    return [];
  }
}

function subscribe(fn: () => void) {
  listeners.add(fn);
  // Another tab of the console marked something.
  window.addEventListener('storage', fn);
  return () => {
    listeners.delete(fn);
    window.removeEventListener('storage', fn);
  };
}

export function useReadMarks(org: string, user: string) {
  const key = storageKey(org, user);
  const text = useSyncExternalStore(subscribe, () => load(key));
  const markRead = useCallback(
    (ids: string[]) => {
      const before = parse(load(key));
      const added = ids.filter((id) => !before.includes(id));
      if (added.length === 0) return;
      // The oldest marks go first; what they were about is long gone.
      const next = JSON.stringify([...before, ...added].slice(-KEEP));
      try {
        localStorage.setItem(key, next);
      } catch {
        memory.set(key, next);
      }
      for (const fn of listeners) fn();
    },
    [key],
  );
  return { read: new Set(parse(text)), markRead };
}
