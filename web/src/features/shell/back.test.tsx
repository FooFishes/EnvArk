import { screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { ORG, renderApp } from './testing';

beforeEach(() => sessionStorage.clear());

const back = () => screen.findByRole('link', { name: '返回' });

describe('back button', () => {
  it('returns to the list as it was filtered', async () => {
    const { user, router } = renderApp(`/o/${ORG}/certs?filter=expiring&sort=name`);
    await user.click(await screen.findByRole('link', { name: 'api-example-com' }));
    await user.click(await back());
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/certs`));
    expect(router.state.location.search).toMatchObject({ filter: 'expiring', sort: 'name' });
  });

  it('leads to the whole list for who came straight to the page', async () => {
    const { user, router } = renderApp(`/o/${ORG}/certs/payment-api/api-example-com`);
    await user.click(await back());
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/certs`));
    expect(router.state.location.search).not.toHaveProperty('projects');
  });

  it('leaves a project at once, however many environments were opened', async () => {
    const { router, user } = renderApp(`/o/${ORG}/projects?q=pay`);
    await screen.findByRole('link', { name: /payment-api/ });
    for (const env of ['dev', 'prod'])
      await router.navigate({
        to: '/o/$org/projects/$project/e/$env',
        params: { org: ORG, project: 'payment-api', env },
      });
    await user.click(await back());
    await waitFor(() => expect(router.state.location.href).toBe(`/o/${ORG}/projects?q=pay`));
  });

  it('is not there on a page of the menu', async () => {
    renderApp(`/o/${ORG}/certs`);
    await screen.findByRole('link', { name: 'api-example-com' });
    expect(screen.queryByRole('link', { name: '返回' })).toBeNull();
  });
});
