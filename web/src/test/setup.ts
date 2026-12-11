import { setupServer } from 'msw/node';
import { afterAll, afterEach, beforeAll } from 'vitest';
import { backupHandlers, resetBackup } from '@/mocks/backup';
import { certsHandlers, resetCerts } from '@/mocks/certs';
import { handlers, resetDB } from '@/mocks/handlers';
import { machineHandlers, resetMachines } from '@/mocks/machines';
import { memberHandlers, resetMembers } from '@/mocks/members';

export const server = setupServer(
  ...memberHandlers,
  ...backupHandlers,
  ...machineHandlers,
  ...certsHandlers,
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
});
afterAll(() => server.close());
