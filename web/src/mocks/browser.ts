import { setupWorker } from 'msw/browser';
import { agentHandlers } from './agents';
import { approvalHandlers } from './approvals';
import { backupHandlers } from './backup';
import { caHandlers } from './ca';
import { certsHandlers } from './certs';
import { cliHandlers } from './cli';
import { databaseHandlers } from './databases';
import { gatewayHandlers } from './gateways';
import { githubHandlers } from './github';
import { handlers } from './handlers';
import { kmsHandlers } from './kms';
import { machineHandlers } from './machines';
import { memberHandlers } from './members';
import { orgHandlers } from './orgs';
import { registrationHandlers } from './registration';
import { rootKeyHandlers } from './rootKey';
import { ssoHandlers } from './sso';
import { syncHandlers } from './sync';

export const worker = setupWorker(
  ...registrationHandlers,
  ...orgHandlers,
  ...memberHandlers,
  ...backupHandlers,
  ...machineHandlers,
  ...certsHandlers,
  ...ssoHandlers,
  ...cliHandlers,
  ...agentHandlers,
  ...syncHandlers,
  ...githubHandlers,
  ...kmsHandlers,
  ...approvalHandlers,
  ...caHandlers,
  ...databaseHandlers,
  ...gatewayHandlers,
  ...rootKeyHandlers,
  ...handlers,
);
