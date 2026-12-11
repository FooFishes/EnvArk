import { setupWorker } from 'msw/browser';
import { backupHandlers } from './backup';
import { handlers } from './handlers';
import { memberHandlers } from './members';

export const worker = setupWorker(...memberHandlers, ...backupHandlers, ...handlers);
