import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useAtOpen } from './version';

describe('useAtOpen', () => {
  it('keeps the value the form opened with until it opens again', () => {
    const { result, rerender } = renderHook(({ open, v }) => useAtOpen(open, v), {
      initialProps: { open: true, v: 'a' },
    });
    expect(result.current).toBe('a');
    rerender({ open: true, v: 'b' });
    expect(result.current).toBe('a');
    rerender({ open: false, v: 'b' });
    rerender({ open: true, v: 'b' });
    expect(result.current).toBe('b');
  });
});
