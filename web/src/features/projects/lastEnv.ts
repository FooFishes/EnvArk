const key = (org: string, project: string) => `envark.lastEnv.${org}.${project}`;

/** Remembers the environment last viewed per project. */
export const lastEnv = {
  get: (org: string, project: string) => localStorage.getItem(key(org, project)),
  set: (org: string, project: string, env: string) => localStorage.setItem(key(org, project), env),
};
