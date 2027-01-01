import { HttpResponse, http } from 'msw';
import { beforeEach } from 'vitest';
import type { MetaOutputBody } from '@/api/gen/types.gen';
import { db } from '@/mocks/handlers';
import { machineHandlers, resetMachines } from '@/mocks/machines';
import { server } from '@/test/setup';
import { serveMembers } from '../testing';

/** Serves 成员与权限 like serveMembers, with machine identities delivered as well. */
export function serveMachines() {
  serveMembers();
  beforeEach(() => {
    resetMachines();
    server.use(
      ...machineHandlers,
      http.get('/api/v1/meta', () =>
        HttpResponse.json<MetaOutputBody>({
          version: 'dev (mock)',
          api_version: 1,
          initialized: db.initialized,
          sealed: false,
          registration: false,
          mcp: false,
          capabilities: [
            'secrets',
            'secret_references',
            'audit',
            'org_settings',
            'members',
            'machine_identities',
          ],
        }),
      ),
    );
  });
}
