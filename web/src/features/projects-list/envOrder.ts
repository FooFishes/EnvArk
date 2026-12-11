const order = ['dev', 'test', 'staging', 'prod'];

/** Environments in the usual order: dev, test, staging, prod, then the rest as given. */
export function sortEnvironments<T extends { name: string }>(envs: T[]): T[] {
  const rank = (name: string) => {
    const i = order.indexOf(name);
    return i < 0 ? order.length : i;
  };
  return envs
    .map((e, i) => ({ e, i }))
    .sort((a, b) => rank(a.e.name) - rank(b.e.name) || a.i - b.i)
    .map(({ e }) => e);
}
