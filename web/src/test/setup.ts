import { setupServer } from 'msw/node';
import { afterAll, afterEach, beforeAll } from 'vitest';
import { backupHandlers, resetBackup } from '@/mocks/backup';
import { handlers, resetDB } from '@/mocks/handlers';
import { machineHandlers, resetMachines } from '@/mocks/machines';
import { memberHandlers, resetMembers } from '@/mocks/members';

export const server = setupServer(...memberHandlers, ...backupHandlers, ...machineHandlers, ...handlers);

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }));
afterEach(() => {
  server.resetHandlers();
  resetDB();
  resetMembers();
  resetBackup();
  resetMachines();
});
afterAll(() => server.close());
