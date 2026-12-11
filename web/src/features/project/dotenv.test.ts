import { describe, expect, it } from 'vitest';
import { dotenvErrorText, parseDotenv } from './dotenv';

describe('parseDotenv', () => {
  it('reads plain lines, export prefixes and comments', () => {
    const { entries, errors } = parseDotenv(
      [
        '# 旧配置',
        'STRIPE_WEBHOOK_SECRET=whsec_51c0',
        '',
        'export LOG_LEVEL=info',
        'SETTLE_CRON=0 3 * * *',
        'URL=https://pay.example.com/refund?a=b#frag',
        'PORT = 8080 # inline comment',
      ].join('\n'),
    );
    expect(errors).toEqual([]);
    expect(entries.map((e) => [e.line, e.key, e.value])).toEqual([
      [2, 'STRIPE_WEBHOOK_SECRET', 'whsec_51c0'],
      [4, 'LOG_LEVEL', 'info'],
      [5, 'SETTLE_CRON', '0 3 * * *'],
      [6, 'URL', 'https://pay.example.com/refund?a=b#frag'],
      [7, 'PORT', '8080'],
    ]);
  });

  it('handles quotes, escapes and multi-line values', () => {
    const { entries, errors } = parseDotenv(
      [
        'A="hello # not a comment"',
        "B='single \\n stays'",
        'C="line1\\nline2\\t\\"q\\""',
        'D="-----BEGIN KEY-----',
        'abc',
        '-----END KEY-----"',
        'E=',
        'F=`tick`',
      ].join('\r\n'),
    );
    expect(errors).toEqual([]);
    const map = Object.fromEntries(entries.map((e) => [e.key, e.value]));
    expect(map).toEqual({
      A: 'hello # not a comment',
      B: 'single \\n stays',
      C: 'line1\nline2\t"q"',
      D: '-----BEGIN KEY-----\nabc\n-----END KEY-----',
      E: '',
      F: 'tick',
    });
    expect(entries.find((e) => e.key === 'D')?.line).toBe(4);
    expect(entries.find((e) => e.key === 'E')?.line).toBe(7);
  });

  it('reports lines it cannot read', () => {
    const { entries, errors } = parseDotenv(
      ['OK=1', 'ALIPAY_APP_ID', '=value', '9KEY=x', 'BAD-NAME=x', 'Q="open'].join('\n'),
    );
    expect(entries.map((e) => e.key)).toEqual(['OK']);
    expect(errors.map(dotenvErrorText)).toEqual([
      '第 2 行无法解析：缺少「=」',
      '第 3 行无法解析：键名为空',
      '第 4 行无法解析：键名无效',
      '第 5 行无法解析：键名无效',
      '第 6 行无法解析：引号未闭合',
    ]);
  });

  it('keeps the last value of a repeated key', () => {
    const { entries } = parseDotenv('A=1\nB=2\nA=3');
    expect(entries.map((e) => [e.key, e.value, e.line])).toEqual([
      ['B', '2', 2],
      ['A', '3', 3],
    ]);
  });
});
