import { setupServer } from 'msw/node';
import { afterAll, afterEach, beforeAll } from 'vitest';
import { backupHandlers, resetBackup } from '@/mocks/backup';
import { handlers, resetDB } from '@/mocks/handlers';
import { memberHandlers, resetMembers } from '@/mocks/members';

export const server = setupServer(...memberHandlers, ...backupHandlers, ...handlers);

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }));
afterEach(() => {
  server.resetHandlers();
  resetDB();
  resetMembers();
  resetBackup();
});
afterAll(() => server.close());
