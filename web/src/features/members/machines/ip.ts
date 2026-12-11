const IPV4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;
const IPV6 = /^[0-9a-fA-F:]+$/;

function isIPv6(addr: string): boolean {
  if (!addr.includes(':') || !IPV6.test(addr) || addr.split('::').length > 2) return false;
  try {
    // The URL parser knows every IPv6 spelling.
    new URL(`http://[${addr}]/`);
    return true;
  } catch {
    return false;
  }
}

/**
 * One IP allowlist entry as the server stores it: a CIDR with the host bits
 * cleared, or a single address as /32 or /128. Null when it is neither.
 */
export function normalizeCidr(raw: string): string | null {
  const [addr = '', bits, extra] = raw.trim().split('/');
  if (extra !== undefined) return null;
  const v4 = IPV4.test(addr);
  if (!v4 && !isIPv6(addr)) return null;
  const max = v4 ? 32 : 128;
  if (bits === undefined) return `${addr.toLowerCase()}/${max}`;
  if (!/^\d{1,3}$/.test(bits) || Number(bits) > max) return null;
  if (!v4) return `${addr.toLowerCase()}/${Number(bits)}`;
  const n = addr.split('.').reduce((acc, o) => acc * 256 + Number(o), 0);
  const size = 2 ** (32 - Number(bits));
  const net = n - (n % size);
  return `${[24, 16, 8, 0].map((sh) => Math.floor(net / 2 ** sh) % 256).join('.')}/${Number(bits)}`;
}

/** Allowlist entries typed one per line (commas and spaces also separate them). */
export function splitAllowlist(text: string): string[] {
  return text
    .split(/[\s,，、]+/)
    .map((x) => x.trim())
    .filter(Boolean);
}

/** The first entry that is not a CIDR or address, numbered from 1. */
export function firstInvalid(entries: string[]): { index: number; entry: string } | undefined {
  const i = entries.findIndex((e) => normalizeCidr(e) === null);
  return i < 0 ? undefined : { index: i + 1, entry: entries[i] ?? '' };
}
