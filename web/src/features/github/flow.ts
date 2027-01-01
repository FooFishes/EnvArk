/**
 * Going to GitHub and coming back. GitHub returns the browser to an address
 * outside any organization, so the tab remembers which one it left from.
 */
const KEY = 'envark.github.org';

export function rememberOrg(org: string) {
  sessionStorage.setItem(KEY, org);
}

export function rememberedOrg(): string | undefined {
  return sessionStorage.getItem(KEY) ?? undefined;
}

/** Posts the manifest of the app to GitHub, which takes it only as a form. */
export function postManifest(url: string, manifest: string) {
  const form = document.createElement('form');
  form.method = 'post';
  form.action = url;
  const field = document.createElement('input');
  field.type = 'hidden';
  field.name = 'manifest';
  field.value = manifest;
  form.append(field);
  document.body.append(form);
  form.submit();
}

export interface GitHubReturnSearch {
  state?: string;
  code?: string;
  /** Set by GitHub when the user refused. */
  error?: string;
  /** "request" when an owner of the GitHub organization still has to approve. */
  setup_action?: string;
}

export function validateGitHubReturn(search: Record<string, unknown>): GitHubReturnSearch {
  // The router reads a code of digits only as a number.
  const str = (v: unknown) =>
    (typeof v === 'string' && v !== '') || typeof v === 'number' ? String(v) : undefined;
  return {
    state: str(search.state),
    code: str(search.code),
    error: str(search.error),
    setup_action: str(search.setup_action),
  };
}
