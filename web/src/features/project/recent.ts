const key = (org: string) => `envark.recentProjects.${org}`;
const MAX = 5;

/** Projects the user opened last, newest first. */
export const recentProjects = {
  get(org: string): string[] {
    try {
      const v: unknown = JSON.parse(localStorage.getItem(key(org)) ?? '[]');
      return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
    } catch {
      return [];
    }
  },
  push(org: string, project: string) {
    const list = [project, ...recentProjects.get(org).filter((p) => p !== project)].slice(0, MAX);
    localStorage.setItem(key(org), JSON.stringify(list));
  },
  remove(org: string, project: string) {
    localStorage.setItem(key(org), JSON.stringify(recentProjects.get(org).filter((p) => p !== project)));
  },
};
