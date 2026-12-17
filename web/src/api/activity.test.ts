import { describe, expect, it } from 'vitest';
import { setLastInput, userIdle } from './activity';

describe('user activity', () => {
  it('counts requests as idle a minute after the last input', () => {
    const now = Date.now();
    setLastInput(now - 30_000);
    expect(userIdle(now)).toBe(false);
    setLastInput(now - 61_000);
    expect(userIdle(now)).toBe(true);
    window.dispatchEvent(new KeyboardEvent('keydown'));
    expect(userIdle()).toBe(false);
  });
});
