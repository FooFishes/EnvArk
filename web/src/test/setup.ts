import { setupServer } from 'msw/node';
import { afterAll, afterEach, beforeAll } from 'vitest';
import { agentHandlers, resetAgents } from '@/mocks/agents';
import { approvalHandlers, resetApprovals } from '@/mocks/approvals';
import { backupHandlers, resetBackup } from '@/mocks/backup';
import { caHandlers, resetCA } from '@/mocks/ca';
import { certsHandlers, resetCerts } from '@/mocks/certs';
import { cliHandlers, resetCli } from '@/mocks/cli';
import { databaseHandlers, resetDatabases } from '@/mocks/databases';
import { gatewayHandlers, resetGateways } from '@/mocks/gateways';
import { githubHandlers, resetGitHub } from '@/mocks/github';
import { handlers, resetDB } from '@/mocks/handlers';
import { kmsHandlers, resetKMS } from '@/mocks/kms';
import { machineHandlers, resetMachines } from '@/mocks/machines';
import { memberHandlers, resetMembers } from '@/mocks/members';
import { orgHandlers, resetOrgs } from '@/mocks/orgs';
import { registrationHandlers, resetRegistration } from '@/mocks/registration';
import { resetRootKey, rootKeyHandlers } from '@/mocks/rootKey';
import { resetSso, ssoHandlers } from '@/mocks/sso';
import { resetSync, syncHandlers } from '@/mocks/sync';

export const server = setupServer(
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

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }));
afterEach(() => {
  server.resetHandlers();
  resetDB();
  resetOrgs();
  resetRegistration();
  resetMembers();
  resetBackup();
  resetMachines();
  resetCerts();
  resetSso();
  resetCli();
  resetAgents();
  resetSync();
  resetGitHub();
  resetKMS();
  resetApprovals();
  resetCA();
  resetDatabases();
  resetGateways();
  resetRootKey();
});
afterAll(() => server.close());
