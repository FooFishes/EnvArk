/**
 * Mock API of agents over MCP (internal/remotemcp): the switch of the
 * instance, the consent page, the page for entering values and the list in
 * 个人设置. Three requests wait to be opened by hand:
 *
 * - /agents/authorize?request=claude: a verified agent in the cloud
 * - /agents/authorize?request=local: a program on this computer, name unverified
 * - /agents/input/demo and /agents/input/protected: values to enter
 * - /agents/confirm/delete, /agents/confirm/approle, /agents/confirm/database:
 *   actions to confirm
 */
import { HttpResponse, http } from 'msw';
import type {
  AgentActionOutputBody,
  AgentAuthorizationOutputBody,
  AgentInputOutputBody,
  AllowAgentInputBody,
  AuthorizedAgent,
  AuthorizedAgentsOutputBody,
  ConfirmAgentActionInputBody,
  FillAgentInputBody,
  McpSettingsOutputBody,
  Problem,
  UpdateAgentInputBody,
  UpdateMcpSettingsInputBody,
} from '@/api/gen/types.gen';
import { type MUser, newId } from './db';
import { audit, db } from './handlers';
import { account } from './membersDb';
import { staleAnswer, versionOf } from './version';

const API = '/api/v1';
const SESSION_KEY = 'envark.mock.session';
const MINUTE = 60_000;
const DAY = 24 * 60 * MINUTE;

const at = (ms: number) => new Date(Date.now() + ms).toISOString();

function seed() {
  const requests: Record<string, AgentAuthorizationOutputBody> = {
    claude: {
      name: 'Claude',
      host: 'claude.ai',
      redirect_host: 'claude.ai',
      local: false,
      asks_write: true,
      expires_at: at(10 * MINUTE),
      grant_days: 90,
    },
    local: {
      name: 'Claude Code',
      redirect_host: 'localhost:53682',
      local: true,
      asks_write: true,
      expires_at: at(10 * MINUTE),
      grant_days: 90,
    },
  };
  const input = (over: Partial<AgentInputOutputBody>): AgentInputOutputBody => ({
    agent: 'Claude',
    org: db.org.slug,
    org_name: db.org.name,
    project: 'payment-api',
    environment: 'dev',
    color: 'celadon',
    protected: false,
    keys: [],
    status: 'waiting',
    expires_at: at(30 * MINUTE),
    ...over,
  });
  const inputs: Record<string, AgentInputOutputBody> = {
    demo: input({
      note: 'Stripe 控制台的 Developers › API keys 页，使用测试模式的密钥',
      keys: [
        { folder: '/payment', key: 'STRIPE_SECRET_KEY', exists: true, multiline: false },
        { folder: '/payment', key: 'STRIPE_WEBHOOK_SECRET', exists: false, multiline: false },
      ],
    }),
    protected: input({
      environment: 'prod',
      color: 'indigo',
      protected: true,
      keys: [{ folder: '/', key: 'SMTP_PASSWORD', exists: false, multiline: false }],
    }),
  };
  const action = (
    over: Pick<AgentActionOutputBody, 'operation' | 'fields'> & Partial<AgentActionOutputBody>,
  ): AgentActionOutputBody => ({
    agent: 'Claude',
    org: db.org.slug,
    org_name: db.org.name,
    secrets: [],
    hides: false,
    status: 'waiting',
    expires_at: at(30 * MINUTE),
    ...over,
  });
  const actions: Record<string, AgentActionOutputBody> = {
    delete: action({
      operation: 'applyChanges',
      fields: [
        { name: 'project', values: ['payment-api'] },
        { name: 'env', values: ['dev'] },
        { name: 'delete_keys', values: ['/LEGACY_TOKEN', '/payment/STRIPE_OLD_KEY'] },
        { name: 'note', values: ['Claude: 迁移到新的 Stripe 密钥后，这两个键不再被引用'] },
      ],
    }),
    approle: action({
      operation: 'createAppRole',
      hides: true,
      fields: [
        { name: 'name', values: ['ci-runner'] },
        { name: 'ip_allowlist', values: ['10.0.0.0/8', '192.168.1.0/24'] },
        { name: 'expires_at', values: [at(180 * DAY)] },
      ],
    }),
    database: action({
      operation: 'createDatabase',
      fields: [
        { name: 'project', values: ['payment-api'] },
        { name: 'name', values: ['orders'] },
        { name: 'kind', values: ['postgres'] },
        { name: 'host', values: ['db.internal'] },
        { name: 'port', values: ['5432'] },
        { name: 'username', values: ['envark_admin'] },
      ],
      secrets: [{ name: 'password', kind: 'text', required: true }],
    }),
  };
  const agents: AuthorizedAgent[] = [
    {
      id: newId(),
      name: 'Claude',
      host: 'claude.ai',
      org: db.org.slug,
      org_name: db.org.name,
      write: true,
      asks_write: true,
      manage: false,
      version: '1',
      projects: [{ project: 'payment-api', environments: ['dev', 'staging'] }, { project: 'web-console' }],
      created_at: at(-6 * DAY),
      last_used_at: at(-12 * MINUTE),
      expires_at: at(84 * DAY),
    },
    {
      id: newId(),
      name: 'Cursor',
      org: db.org.slug,
      org_name: db.org.name,
      write: false,
      asks_write: false,
      manage: true,
      version: '1',
      projects: null,
      created_at: at(-20 * DAY),
      last_used_at: at(-3 * DAY),
      expires_at: at(70 * DAY),
    },
  ];
  return { on: true, requests, answered: new Set<string>(), inputs, actions, agents };
}

// Seeded on first use: this module and handlers.ts import each other.
let current: ReturnType<typeof seed> | undefined;
const state = () => {
  current ??= seed();
  return current;
};

export function resetAgents() {
  current = undefined;
}

/** Whether the endpoint is on, for the instance metadata. */
export const mcpOn = () => state().on;

function problem(status: number, code: string) {
  const body: Problem = { status, code, title: code, errors: [] };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

function caller(): MUser | Response {
  const u = db.users.find((x) => x.username === globalThis.localStorage?.getItem(SESSION_KEY));
  return u && !account(u).disabled ? u : problem(401, 'unauthenticated');
}

function settings(): McpSettingsOutputBody {
  return {
    enabled: state().on,
    endpoint: `${globalThis.location?.origin ?? ''}/mcp`,
    version: versionOf(state().on),
  };
}

/** An unanswered authorization request, or the refusal. */
function waiting(id: string): AgentAuthorizationOutputBody | Response {
  if (!state().on) return problem(409, 'agent_off');
  const r = state().requests[id];
  if (!r) return problem(410, 'agent_request_expired');
  return state().answered.has(id) ? problem(409, 'agent_request_answered') : r;
}

/** An input page, for the user who authorized the agent. */
function inputOf(id: string, u: MUser): AgentInputOutputBody | Response {
  const r = state().inputs[id];
  if (!r) return problem(404, 'agent_input_not_found');
  return u.username === 'alice' ? r : problem(403, 'agent_input_other_user');
}

/** An action to confirm, for the user who authorized the agent. */
function actionOf(id: string, u: MUser): AgentActionOutputBody | Response {
  const r = state().actions[id];
  if (!r) return problem(404, 'agent_input_not_found');
  return u.username === 'alice' ? r : problem(403, 'agent_input_other_user');
}

export const agentHandlers = [
  http.get(`${API}/instance/mcp`, () => {
    const u = caller();
    if (u instanceof Response) return u;
    return u.instanceAdmin ? HttpResponse.json(settings()) : problem(403, 'forbidden');
  }),
  http.put<never, UpdateMcpSettingsInputBody>(`${API}/instance/mcp`, async ({ request }) => {
    const u = caller();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    const body = await request.json();
    const refused = staleAnswer(body.version, settings().version);
    if (refused) return refused;
    state().on = body.enabled;
    audit(u.username, 'instance.mcp_update', 'instance', 'mcp', { enabled: body.enabled });
    return HttpResponse.json(settings());
  }),

  http.get<{ request: string }>(`${API}/auth/agents/requests/:request`, ({ params }) => {
    const u = caller();
    if (u instanceof Response) return u;
    const r = waiting(params.request);
    return r instanceof Response ? r : HttpResponse.json(r);
  }),
  http.post<{ request: string }, AllowAgentInputBody>(
    `${API}/auth/agents/requests/:request/allow`,
    async ({ params, request }) => {
      const u = caller();
      if (u instanceof Response) return u;
      const r = waiting(params.request);
      if (r instanceof Response) return r;
      const body = await request.json();
      state().answered.add(params.request);
      state().agents.unshift({
        id: newId(),
        name: r.name,
        host: r.host,
        org: db.org.slug,
        org_name: db.org.name,
        write: body.write,
        asks_write: r.asks_write,
        manage: body.manage ?? false,
        version: '1',
        projects: body.projects ?? null,
        created_at: at(0),
        last_used_at: at(0),
        expires_at: at(90 * DAY),
      });
      audit(u.username, 'agent.authorize', 'agent', r.name, {
        write: body.write,
        ...(body.projects ? { projects: body.projects.map((p) => p.project) } : { all_projects: true }),
      });
      return HttpResponse.json({ redirect_to: '/profile?code=mock' });
    },
  ),
  http.post<{ request: string }>(`${API}/auth/agents/requests/:request/deny`, ({ params }) => {
    const u = caller();
    if (u instanceof Response) return u;
    const r = waiting(params.request);
    if (r instanceof Response) return r;
    state().answered.add(params.request);
    return HttpResponse.json({ redirect_to: '/profile?error=access_denied' });
  }),

  http.get(`${API}/me/agents`, () => {
    const u = caller();
    if (u instanceof Response) return u;
    return HttpResponse.json<AuthorizedAgentsOutputBody>({
      agents: u.username === 'alice' ? state().agents : [],
    });
  }),
  http.put<{ id: string }, UpdateAgentInputBody>(`${API}/me/agents/:id`, async ({ params, request }) => {
    const u = caller();
    if (u instanceof Response) return u;
    const agent = state().agents.find((a) => a.id === params.id);
    if (!agent) return problem(404, 'not_found');
    const { version, ...scope } = await request.json();
    const refused = staleAnswer(version, agent.version);
    if (refused) return refused;
    if (scope.write && !agent.asks_write) return problem(422, 'validation_failed');
    Object.assign(agent, scope, { version: versionOf(scope) });
    audit(u.username, 'agent.update', 'agent', agent.name, { write: scope.write, manage: scope.manage });
    return new HttpResponse(null, { status: 204 });
  }),
  http.delete<{ id: string }>(`${API}/me/agents/:id`, ({ params }) => {
    const u = caller();
    if (u instanceof Response) return u;
    const agent = state().agents.find((a) => a.id === params.id);
    if (!agent) return problem(404, 'not_found');
    state().agents = state().agents.filter((a) => a !== agent);
    audit(u.username, 'agent.revoke', 'agent', agent.name, {});
    return new HttpResponse(null, { status: 204 });
  }),

  http.get<{ input: string }>(`${API}/agent-inputs/:input`, ({ params }) => {
    const u = caller();
    if (u instanceof Response) return u;
    const r = inputOf(params.input, u);
    return r instanceof Response ? r : HttpResponse.json(r);
  }),
  http.post<{ input: string }, FillAgentInputBody>(
    `${API}/agent-inputs/:input`,
    async ({ params, request }) => {
      const u = caller();
      if (u instanceof Response) return u;
      const r = inputOf(params.input, u);
      if (r instanceof Response) return r;
      if (r.status !== 'waiting') return problem(409, 'agent_input_answered');
      const { values } = await request.json();
      if (values.length !== r.keys.length || values.some((v) => v === ''))
        return problem(422, 'validation_failed');
      r.status = r.protected ? 'waiting_approval' : 'filled';
      audit(u.username, 'agent.input', 'environment', `${r.project}/${r.environment}`, {
        agent: r.agent,
        keys: r.keys.map((k) => k.key),
      });
      return HttpResponse.json(r);
    },
  ),
  http.post<{ input: string }>(`${API}/agent-inputs/:input/decline`, ({ params }) => {
    const u = caller();
    if (u instanceof Response) return u;
    const r = inputOf(params.input, u);
    if (r instanceof Response) return r;
    if (r.status !== 'waiting') return problem(409, 'agent_input_answered');
    r.status = 'declined';
    return HttpResponse.json(r);
  }),

  http.get<{ action: string }>(`${API}/agent-actions/:action`, ({ params }) => {
    const u = caller();
    if (u instanceof Response) return u;
    const r = actionOf(params.action, u);
    return r instanceof Response ? r : HttpResponse.json(r);
  }),
  http.post<{ action: string }, ConfirmAgentActionInputBody>(
    `${API}/agent-actions/:action`,
    async ({ params, request }) => {
      const u = caller();
      if (u instanceof Response) return u;
      const r = actionOf(params.action, u);
      if (r instanceof Response) return r;
      if (r.status !== 'waiting') return problem(409, 'agent_input_answered');
      const { secrets } = await request.json();
      if (r.secrets.some((s) => s.required && !secrets?.[s.name])) return problem(422, 'validation_failed');
      r.status = 'done';
      const results: AgentActionOutputBody['results'] = r.hides
        ? [
            { name: 'approle.client_id', value: 'b1946ac9-2492-4d23-a7c5-0c1d2e3f4a5b', secret: false },
            { name: 'secret', value: 'mock-approle-secret', secret: true },
          ]
        : undefined;
      return HttpResponse.json({ ...r, results });
    },
  ),
  http.post<{ action: string }>(`${API}/agent-actions/:action/decline`, ({ params }) => {
    const u = caller();
    if (u instanceof Response) return u;
    const r = actionOf(params.action, u);
    if (r instanceof Response) return r;
    if (r.status !== 'waiting') return problem(409, 'agent_input_answered');
    r.status = 'declined';
    return HttpResponse.json(r);
  }),
];
