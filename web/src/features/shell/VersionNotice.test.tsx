import { screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { MetaOutputBody } from '@/api/gen/types.gen';
import { API_VERSION } from '@/api/version';
import { server } from '@/test/setup';
import { ORG, renderApp } from './testing';

function serverAt(version: string, apiVersion: number) {
  server.use(
    http.get('/api/v1/meta', () =>
      HttpResponse.json<MetaOutputBody>({
        version,
        api_version: apiVersion,
        initialized: true,
        sealed: false,
        registration: false,
        mcp: false,
        capabilities: ['secrets', 'audit'],
      }),
    ),
  );
}

describe('version notice', () => {
  it('names both versions while the server speaks another API version', async () => {
    serverAt('2.0.0', API_VERSION + 1);
    renderApp(`/o/${ORG}/projects`);
    const notice = await screen.findByText(/^Web 控制台与服务端的版本不兼容/);
    expect(notice.textContent).toBe('Web 控制台与服务端的版本不兼容：控制台 dev，服务端 2.0.0');
  });

  it('stays hidden while the API versions match', async () => {
    serverAt('1.0.3', API_VERSION);
    renderApp(`/o/${ORG}/projects`);
    expect(await screen.findByRole('table')).toBeTruthy();
    expect(screen.queryByText(/版本不兼容/)).toBeNull();
  });
});
