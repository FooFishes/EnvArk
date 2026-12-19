/**
 * What a project is called on screen: its display name, or its name (the
 * identifier) when it has none. The identifier stays what paths, references
 * and the command line use.
 */
export function projectTitle(p: { name: string; display_name?: string }): string {
  return p.display_name || p.name;
}

/** Whether a project's text matches a filter: its identifier or its display name. */
export function projectMatches(p: { name: string; display_name?: string }, needle: string): boolean {
  const q = needle.trim().toLowerCase();
  return !q || p.name.includes(q) || (p.display_name ?? '').toLowerCase().includes(q);
}
