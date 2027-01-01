import { agents } from './agents';
import { approvals } from './approvals';
import { audit } from './audit';
import { certs } from './certs';
import { cli } from './cli';
import { common } from './common';
import { entry } from './entry';
import { github } from './github';
import { history } from './history';
import { home } from './home';
import { inbox } from './inbox';
import { instance } from './instance';
import { kms } from './kms';
import { members } from './members';
import { profile } from './profile';
import { project } from './project';
import { projectsList } from './projects-list';
import { session } from './session';
import { settings } from './settings';
import { share } from './share';
import { shell } from './shell';
import { sync } from './sync';

/** The English catalog: the Chinese text of each message, and its translation. */
export const en = {
  ...common,
  ...agents,
  ...approvals,
  ...audit,
  ...certs,
  ...cli,
  ...entry,
  ...github,
  ...history,
  ...home,
  ...inbox,
  ...instance,
  ...kms,
  ...members,
  ...profile,
  ...project,
  ...projectsList,
  ...session,
  ...settings,
  ...share,
  ...shell,
  ...sync,
} as const;
