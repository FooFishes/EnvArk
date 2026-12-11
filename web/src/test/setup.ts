import { setupServer } from 'msw/node';
import { afterAll, afterEach, beforeAll } from 'vitest';
import { handlers, resetDB } from '@/mocks/handlers';
import { memberHandlers, resetMembers } from '@/mocks/members';

export const server = setupServer(...memberHandlers, ...handlers);

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }));
afterEach(() => {
  server.resetHandlers();
  resetDB();
  resetMembers();
});
afterAll(() => server.close());
