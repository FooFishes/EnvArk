import { describe, expect, it } from 'vitest';
import { isEmail } from './email';

const label = 'd'.repeat(63);

/** The same addresses as TestValidEmail in internal/instance. */
describe('isEmail', () => {
  it.each([
    'alice@example.com',
    'Bob.Smith+ops@例子.中国',
    "o'neil_1@a-b.co",
    'a@b.c',
    'x@sub.corp.local',
    `${'a'.repeat(64)}@${label}.com`,
  ])('takes %s', (v) => expect(isEmail(v)).toBe(true));

  it.each([
    '',
    'alice',
    'alice@',
    '@example.com',
    'alice @example.com',
    'alice@example.com\n',
    ' alice@example.com',
    'a@b.comc@d.com',
    'a@localhost',
    'a@.com',
    'a@b..com',
    'a@b.com.',
    'a@-b.com',
    'a@b-.com',
    'a@b_c.com',
    '.a@b.com',
    'a.@b.com',
    'a..b@c.com',
    'a,b@c.com',
    '<a@b.com>',
    'Alice <a@b.com>',
    '"a b"@c.com',
    'a@10.0.0.1',
    'a@[10.0.0.1]',
    `${'a'.repeat(65)}@b.com`,
    `a@${label}d.com`,
    `a@${`${label}.`.repeat(4)}com`,
  ])('refuses %j', (v) => expect(isEmail(v)).toBe(false));
});
