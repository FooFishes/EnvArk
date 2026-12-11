import { setupServer } from 'msw/node';
import { afterAll, afterEach, beforeAll } from 'vitest';
import { backupHandlers, resetBackup } from '@/mocks/backup';
import { certsHandlers, resetCerts } from '@/mocks/certs';
import { handlers, resetDB } from '@/mocks/handlers';
import { machineHandlers, resetMachines } from '@/mocks/machines';
import { memberHandlers, resetMembers } from '@/mocks/members';
import { resetSso, ssoHandlers } from '@/mocks/sso';

export const server = setupServer(
  ...memberHandlers,
  ...backupHandlers,
  ...machineHandlers,
  ...certsHandlers,
  ...ssoHandlers,
  ...handlers,
);

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }));
afterEach(() => {
  server.resetHandlers();
  resetDB();
  resetMembers();
  resetBackup();
  resetMachines();
  resetCerts();
  resetSso();
});
afterAll(() => server.close());
