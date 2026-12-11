import { setupWorker } from 'msw/browser';
import { handlers } from './handlers';
import { memberHandlers } from './members';

export const worker = setupWorker(...memberHandlers, ...handlers);
