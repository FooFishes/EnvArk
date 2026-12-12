import { setupWorker } from 'msw/browser';
import { backupHandlers } from './backup';
import { certsHandlers } from './certs';
import { cliHandlers } from './cli';
import { handlers } from './handlers';
import { machineHandlers } from './machines';
import { memberHandlers } from './members';
import { ssoHandlers } from './sso';
import { syncHandlers } from './sync';

export const worker = setupWorker(
  ...memberHandlers,
  ...backupHandlers,
  ...machineHandlers,
  ...certsHandlers,
  ...ssoHandlers,
  ...cliHandlers,
  ...syncHandlers,
  ...handlers,
);
