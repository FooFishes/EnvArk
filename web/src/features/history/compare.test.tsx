import { cleanup, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { renderAt } from './renderAt';

afterEach(() => cleanup());

function cells(key: string) {
  const row = screen.getByText(key).closest('tr');
  if (!row) throw new Error(`no row for ${key}`);
  return [...row.querySelectorAll('td')];
}

describe('compare environments', () => {
  it('highlights a key missing from one environment', async () => {
    const { settled } = renderAt('/o/k7m2xq9p/projects/payment-api/compare');
    await screen.findByText('/stripe/STRIPE_PRIVATE_KEY', {}, { timeout: 3000 });

    const heads = screen.getAllByRole('columnheader').map((th) => th.textContent);
    expect(heads).toEqual(['键名', 'dev缺少 3 项', 'staging缺少 2 项', 'prod']);

    // dev has no STRIPE_PRIVATE_KEY; staging and prod do.
    const [dev, staging, prod] = cells('/stripe/STRIPE_PRIVATE_KEY');
    expect(dev?.hasAttribute('data-missing')).toBe(true);
    expect(dev?.textContent).toBe('缺少');
    expect(staging?.hasAttribute('data-missing')).toBe(false);
    expect(prod?.hasAttribute('data-missing')).toBe(false);
    expect(within(prod as HTMLElement).getByRole('img', { name: '有' })).toBeTruthy();

    // A key every environment has is not highlighted.
    expect(cells('/db/DATABASE_URL').some((td) => td.hasAttribute('data-missing'))).toBe(false);
    await settled();
  });

  it('filters to keys with a missing environment', async () => {
    const user = userEvent.setup();
    const { settled } = renderAt('/o/k7m2xq9p/projects/payment-api/compare');
    await screen.findByText('/stripe/STRIPE_PRIVATE_KEY', {}, { timeout: 3000 });

    await user.click(screen.getByRole('button', { name: '有缺失（3）' }));
    const rows = screen.getAllByRole('rowheader').map((th) => th.textContent);
    expect(rows).toEqual([
      '/certs/APPLE_PAY_CERT',
      '/observability/SENTRY_DSN',
      '/stripe/STRIPE_PRIVATE_KEY',
    ]);

    await user.type(screen.getByLabelText('筛选键名'), 'sentry');
    expect(screen.getAllByRole('rowheader').map((th) => th.textContent)).toEqual([
      '/observability/SENTRY_DSN',
    ]);
    expect(screen.getByRole('button', { name: '全部（1）' })).toBeTruthy();
    await settled();
  });
});
