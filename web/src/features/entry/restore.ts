/** Reading a snapshot and a recovery kit in the browser, before they are uploaded. */

/** The server accepts snapshots up to this size. */
export const MAX_SNAPSHOT = 4 * 1024 ** 3;

const AGE_MAGIC = 'age-encryption.org/v1\n';
const MAGIC = 'envark-snapshot ';
const FORMAT = 1;
/** The plaintext header is the second line and at most this long. */
const HEAD = 1024 * 1024;

export interface SnapshotInfo {
  /** Encrypted to a backup public key: its private key is needed. */
  encrypted: boolean;
  version?: string;
  fingerprint?: string;
  createdAt?: string;
  /** Why the file cannot be restored, as an error code. */
  error?: string;
}

/** Reads the start of a snapshot: whether it is encrypted, and else its header. */
export async function readSnapshot(file: Blob): Promise<SnapshotInfo> {
  if (file.size > MAX_SNAPSHOT) return { encrypted: false, error: 'file_too_large' };
  const head = await file.slice(0, HEAD).text();
  if (head.startsWith(AGE_MAGIC)) return { encrypted: true };
  const end = head.indexOf('\n');
  const magic = end < 0 ? head : head.slice(0, end);
  if (!magic.startsWith(MAGIC)) return { encrypted: false, error: 'snapshot_invalid' };
  const format = Number(magic.slice(MAGIC.length));
  if (!Number.isInteger(format)) return { encrypted: false, error: 'snapshot_invalid' };
  if (format > FORMAT) return { encrypted: false, error: 'snapshot_too_new' };
  if (format < 1) return { encrypted: false, error: 'snapshot_invalid' };
  const next = head.indexOf('\n', end + 1);
  if (next < 0) return { encrypted: false, error: 'snapshot_invalid' };
  try {
    const h = JSON.parse(head.slice(end + 1, next)) as {
      server_version?: unknown;
      fingerprint?: unknown;
      created_at?: unknown;
    };
    const text = (v: unknown) => (typeof v === 'string' && v !== '' ? v : undefined);
    return {
      encrypted: false,
      version: text(h.server_version),
      fingerprint: text(h.fingerprint),
      createdAt: text(h.created_at),
    };
  } catch {
    return { encrypted: false, error: 'snapshot_invalid' };
  }
}

/** The labels of a recovery kit, in each language the server writes one in (internal/instance). */
const FINGERPRINT = ['Instance fingerprint', '实例指纹'];
const CODE = ['Root key recovery code', '根密钥恢复码'];

/** What follows one of the labels at the start of a line. */
function after(line: string, labels: string[]): string | undefined {
  const label = labels.find((l) => line.startsWith(l));
  return label && line.slice(label.length).trim();
}

/** The instance fingerprint printed on a recovery kit, or undefined when it is not one. */
export function kitFingerprint(text: string): string | undefined {
  let fingerprint: string | undefined;
  let code = false;
  for (const raw of text.split('\n')) {
    const line = raw.trim();
    fingerprint ??= after(line, FINGERPRINT);
    code ||= Boolean(after(line, CODE));
  }
  return fingerprint?.startsWith('SHA256:') && code ? fingerprint : undefined;
}

/** Whether two fingerprints are the same, ignoring spaces and case. */
export function sameFingerprint(a: string, b: string): boolean {
  const norm = (s: string) => s.replace(/\s+/g, '').toLowerCase();
  return norm(a) === norm(b);
}

/**
 * The root key recovery code as the server takes it, or undefined when the
 * text is not one: 52 characters of Base32, in any case, with or without the
 * separators between groups.
 */
export function recoveryCode(text: string): string | undefined {
  const clean = text.replace(/[\s-]/g, '').toUpperCase();
  return /^[A-Z2-7]{52}$/.test(clean) ? clean : undefined;
}

/** Whether a pasted text holds an age private key: a line starting with AGE-SECRET-KEY-. */
export function hasPrivateKey(text: string): boolean {
  return text.split('\n').some((l) => l.trim().toUpperCase().startsWith('AGE-SECRET-KEY-'));
}

/** Where each error of the restore request is fixed: the snapshot step or the kit step. */
export function stepOf(code: string): 0 | 1 | undefined {
  if (code.startsWith('kit_')) return 1;
  if (code.startsWith('snapshot_') || code.startsWith('backup_key_') || code === 'file_too_large') return 0;
  return undefined;
}
