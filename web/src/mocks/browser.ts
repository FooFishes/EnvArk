import { setupWorker } from 'msw/browser';
import { backupHandlers } from './backup';
import { handlers } from './handlers';
import { machineHandlers } from './machines';
import { memberHandlers } from './members';

export const worker = setupWorker(...memberHandlers, ...backupHandlers, ...machineHandlers, ...handlers);
