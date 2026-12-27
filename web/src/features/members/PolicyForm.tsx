import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useBlocker, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { KeyRound } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import {
  createPolicyMutation,
  getGroupOptions,
  listCertificatesOptions,
  listCertTemplatesOptions,
  listDatabasesOptions,
  listGroupsOptions,
  listKmsKeysOptions,
  listMachineIdentitiesOptions,
  listMembersOptions,
  listProjectsOptions,
  previewScopeOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { ScopeMatch } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import {
  Button,
  buttonClass,
  Checkbox,
  ConfirmDialog,
  defaultEnvColor,
  EnvChip,
  FilterChip,
  fieldStyles,
  Input,
  layout,
  Tag,
  useToast,
} from '@/ui';
import { invalidateMembers, useMembersAccess } from './access';
import { memberError, memberFieldError, memberMessage } from './errors';
import { actionsFor } from './labels';
import styles from './Members.module.css';
import { machineKindLabels } from './machines/labels';
import { Picker } from './Picker';
import p from './PolicyForm.module.css';
import { parseResourceScope, parseScope, type ResourceKind, resourceKind } from './scope';
import { useDebounced } from './ui';

type SubjectType = 'user' | 'group' | 'machine';

const subjectTypeNames: Record<SubjectType, string> = {
  user: tr('用户||one'),
  group: tr('用户组||one'),
  machine: tr('机器身份||one'),
};

export interface PolicyFormInitial {
  subject_type?: SubjectType;
  /** User, group or machine identity id. */
  subject?: string;
  /** Project name. */
  project?: string;
}

const SCOPE_HINT = tr(
  '按 环境:路径 书写，末尾的 * 匹配该文件夹下的全部密钥与子文件夹；KMS 密钥写作 kms:* 或 kms:密钥名，证书写作 cert:* 或 cert:证书名，签发模板写作 tpl:* 或 tpl:模板名，数据库连接写作 db:* 或 db:连接名',
);
const DEFAULT_ACTIONS = ['list', 'read'];
const defaultActions = (kind: ResourceKind | null) =>
  kind === 'kms'
    ? ['sign']
    : kind === 'cert'
      ? ['view']
      : kind === 'tpl'
        ? ['issue']
        : kind === 'db'
          ? ['creds']
          : DEFAULT_ACTIONS;

/** How long a grant lasts: for good, a preset length, or until a chosen time. */
type Term = 'forever' | '1h' | '1d' | '7d' | 'custom';
const termChoices: { id: Term; label: string }[] = [
  { id: 'forever', label: tr('长期') },
  { id: '1h', label: tr('1 小时') },
  { id: '1d', label: tr('1 天') },
  { id: '7d', label: tr('7 天') },
  { id: 'custom', label: tr('指定时间') },
];
const HOUR = 3_600_000;
const termLength: Partial<Record<Term, number>> = { '1h': HOUR, '1d': 24 * HOUR, '7d': 7 * 24 * HOUR };

/** The expiry of a term, as ISO text; undefined for good or an unfinished custom time. */
function expiryOf(term: Term, custom: string): string | undefined {
  const length = termLength[term];
  if (length) return new Date(Date.now() + length).toISOString();
  if (term !== 'custom' || !custom) return undefined;
  const at = new Date(custom);
  return Number.isNaN(at.getTime()) ? undefined : at.toISOString();
}

/** How the form names one resource of a kind and every one of them. */
const resourceWords: Record<
  ResourceKind,
  {
    one: string;
    all: string;
    matching: string;
    matched: (n: number) => string;
    missing: (project: string, name: string) => string;
  }
> = {
  kms: {
    one: tr('KMS 密钥||one'),
    all: tr('全部 KMS 密钥'),
    matching: tr('匹配的 KMS 密钥'),
    matched: (n) => tr('匹配 {n} 把 KMS 密钥', { n }),
    missing: (project, name) => tr('{project}中没有 KMS 密钥{name}', { project, name }),
  },
  cert: {
    one: tr('证书||one'),
    all: tr('全部证书'),
    matching: tr('匹配的证书'),
    matched: (n) => tr('匹配 {n} 张证书', { n }),
    missing: (project, name) => tr('{project}中没有证书{name}', { project, name }),
  },
  tpl: {
    one: tr('签发模板||one'),
    all: tr('全部签发模板'),
    matching: tr('匹配的签发模板'),
    matched: (n) => tr('匹配 {n} 个签发模板', { n }),
    missing: (project, name) => tr('{project}中没有签发模板{name}', { project, name }),
  },
  db: {
    one: tr('数据库连接||one'),
    all: tr('全部数据库连接'),
    matching: tr('匹配的数据库连接'),
    matched: (n) => tr('匹配 {n} 个数据库连接', { n }),
    missing: (project, name) => tr('{project}中没有数据库连接{name}', { project, name }),
  },
};

/** 新建路径策略: subject, project, scope and actions, with the keys the scope matches. */
export function PolicyForm({ org, initial }: { org: string; initial: PolicyFormInitial }) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const access = useMembersAccess(org);
  const ids = {
    subject: useId(),
    project: useId(),
    scope: useId(),
    scopeHint: useId(),
    status: useId(),
    actions: useId(),
    term: useId(),
    until: useId(),
  };
  const canUsers = access.users !== 'none';
  const canGroups = access.groups !== 'none';
  const canMachines = access.machines !== 'none';
  const types = (['user', 'group', 'machine'] as const).filter(
    (t) => ({ user: canUsers, group: canGroups, machine: canMachines })[t],
  );

  const { data: members } = useQuery({ ...listMembersOptions({ path: { org } }), enabled: canUsers });
  const { data: groups } = useQuery({ ...listGroupsOptions({ path: { org } }), enabled: canGroups });
  const { data: machines } = useQuery({
    ...listMachineIdentitiesOptions({ path: { org } }),
    enabled: canMachines,
  });
  const { data: projects } = useQuery(listProjectsOptions({ path: { org } }));

  const startType: SubjectType =
    initial.subject_type ?? (canGroups ? 'group' : canUsers ? 'user' : canMachines ? 'machine' : 'group');
  const [subjectType, setSubjectType] = useState<SubjectType>(startType);
  const [subject, setSubject] = useState<string | null>(initial.subject ?? null);
  const [project, setProject] = useState<string | null>(initial.project ?? null);
  const [scope, setScope] = useState('');
  const [actions, setActions] = useState<string[]>(DEFAULT_ACTIONS);
  const [term, setTerm] = useState<Term>('forever');
  const [until, setUntil] = useState('');
  const [singleUse, setSingleUse] = useState(false);
  const [submitted, setSubmitted] = useState(false);

  const { data: group } = useQuery({
    ...getGroupOptions({ path: { org, group: subject ?? '' } }),
    enabled: subjectType === 'group' && Boolean(subject) && canGroups,
  });

  const create = useMutation({ ...createPolicyMutation() });

  const projectInfo = projects?.projects.find((x) => x.name === project);
  const envNames = projectInfo?.environments.map((e) => e.name) ?? [];
  const envColor = (name: string) =>
    projectInfo?.environments.find((e) => e.name === name)?.color ?? defaultEnvColor(name);

  // The preview follows the scope once typing pauses.
  const settled = useDebounced(scope.trim(), 300);
  const settledScope = parseScope(settled);
  const kind = resourceKind(scope);
  const settledResource = parseResourceScope(settled);
  const inProject = { path: { org }, query: { project: project ? [project] : [] } };
  const kmsKeys = useQuery({
    ...listKmsKeysOptions(inProject),
    enabled: Boolean(project && settledResource?.kind === 'kms'),
  });
  const certs = useQuery({
    ...listCertificatesOptions(inProject),
    enabled: Boolean(project && settledResource?.kind === 'cert'),
  });
  const templates = useQuery({
    ...listCertTemplatesOptions({ path: { org, project: project ?? '' } }),
    enabled: Boolean(project && settledResource?.kind === 'tpl'),
  });
  const databases = useQuery({
    ...listDatabasesOptions(inProject),
    enabled: Boolean(project && settledResource?.kind === 'db'),
  });
  // The names in the project of the kind the settled scope names, once loaded.
  const resourceNames =
    settledResource?.kind === 'kms'
      ? kmsKeys.data?.keys.map((k) => k.name)
      : settledResource?.kind === 'cert'
        ? certs.data?.certificates.map((c) => c.name)
        : settledResource?.kind === 'tpl'
          ? templates.data?.templates.map((t) => t.name)
          : settledResource?.kind === 'db'
            ? databases.data?.databases.map((d) => d.name)
            : undefined;
  const resourceMatches =
    project && settledResource && resourceNames
      ? resourceNames.filter((n) => settledResource.name === '*' || n === settledResource.name)
      : undefined;
  // Machine identities may not manage KMS keys or database connections.
  const actionChoices = actionsFor(scope).filter(
    (a) => !((kind === 'kms' || kind === 'db') && a.id === 'manage' && subjectType === 'machine'),
  );
  const preview = useQuery({
    ...previewScopeOptions({ path: { org }, query: { project: project ?? '', scope: settled } }),
    enabled: Boolean(project && settledScope),
    placeholderData: keepPreviousData,
  });
  const matches = project && settledScope ? preview.data : undefined;

  const scopeProblem = (text: string): string | undefined => {
    const t = text.trim();
    if (!t) return submitted ? tr('未填写授权范围') : undefined;
    if (resourceKind(t)) {
      const r = parseResourceScope(t);
      if (!r) return memberMessage('invalid_scope');
      // Judged against the names loaded for the settled scope only.
      const loaded = settledResource?.kind === r.kind ? resourceNames : undefined;
      if (r.name !== '*' && project && loaded && !loaded.includes(r.name)) {
        return resourceWords[r.kind].missing(project, r.name);
      }
      return undefined;
    }
    const parsed = parseScope(t);
    if (!parsed) return memberMessage('invalid_scope');
    if (projectInfo && parsed.env !== '*' && !envNames.includes(parsed.env)) {
      return tr('{project}中没有环境{env}', { project: project ?? '', env: parsed.env });
    }
    return undefined;
  };

  const subjectError =
    (submitted && !subject ? tr('未选择授权对象') : undefined) ??
    memberFieldError(create.error, 'body.subject_id');
  const projectError =
    (submitted && !project ? tr('未选择项目') : undefined) ?? memberFieldError(create.error, 'body.project');
  // While typing, wait for the pause before judging the scope.
  const scopeError =
    (submitted ? scopeProblem(scope) : settled === scope.trim() ? scopeProblem(settled) : undefined) ??
    memberFieldError(create.error, 'body.scope');
  const actionsError =
    (submitted && actions.length === 0 ? tr('未勾选动作权限') : undefined) ??
    memberFieldError(create.error, 'body.actions');
  const singleUseError =
    (singleUse && actions.includes('manage') ? memberMessage('single_use_manage') : undefined) ??
    memberFieldError(create.error, 'body.single_use');
  const untilError =
    (submitted && term === 'custom' && !expiryOf(term, until) ? tr('未填写到期时间') : undefined) ??
    (term === 'custom' && until && new Date(until).getTime() <= Date.now()
      ? tr('到期时间须晚于现在')
      : undefined) ??
    memberFieldError(create.error, 'body.expires_at');
  const fieldErrors = Boolean(
    subjectError || projectError || scopeError || actionsError || untilError || singleUseError,
  );
  const formError = create.error && !fieldErrors ? memberError(create.error) : undefined;

  const dirty =
    subjectType !== startType ||
    subject !== (initial.subject ?? null) ||
    project !== (initial.project ?? null) ||
    scope !== '' ||
    actions.join() !== DEFAULT_ACTIONS.join() ||
    term !== 'forever' ||
    singleUse;
  // Switching between secret paths, KMS keys and certificates swaps the actions offered.
  const setScopeText = (text: string) => {
    const next = resourceKind(text);
    if (next !== kind) setActions(defaultActions(next));
    setScope(text);
  };
  const blocker = useBlocker({
    shouldBlockFn: () => dirty,
    enableBeforeUnload: () => dirty,
    withResolver: true,
  });

  const submit = () => {
    setSubmitted(true);
    create.reset();
    if (!subject || !project || actions.length === 0 || scopeProblem(scope) || !scope.trim()) return;
    const expiresAt = expiryOf(term, until);
    if (term === 'custom' && (!expiresAt || new Date(expiresAt).getTime() <= Date.now())) return;
    if (singleUse && actions.includes('manage')) return;
    create.mutate(
      {
        path: { org },
        body: {
          subject_type: subjectType,
          subject_id: subject,
          project,
          scope: scope.trim(),
          actions,
          expires_at: expiresAt,
          single_use: singleUse || undefined,
        },
      },
      {
        onSuccess: () => {
          void invalidateMembers(qc);
          toast(expiresAt || singleUse ? tr('已新建临时授权') : tr('已新建路径策略'));
          void navigate({ to: '/o/$org/members/policies', params: { org }, ignoreBlocker: true });
        },
      },
    );
  };

  const machineOption = (id: string, name: string, kind: 'approle' | 'oidc') => ({
    value: id,
    label: (
      <span className={p.option}>
        {name}
        <span className={styles.meta}>{machineKindLabels[kind]}</span>
      </span>
    ),
  });
  const subjectOptions =
    subjectType === 'user'
      ? (members?.members ?? []).map((m) => ({ value: m.id, label: m.username }))
      : subjectType === 'group'
        ? (groups?.groups ?? []).map((g) => ({ value: g.id, label: g.name }))
        : [
            ...(machines?.approles ?? []).map((r) => machineOption(r.id, r.name, 'approle')),
            ...(machines?.trust_rules ?? []).map((r) => machineOption(r.id, r.name, 'oidc')),
          ];
  const groupMembers = group?.members.map((m) => m.username) ?? [];

  return (
    <section className={clsx(layout.island, p.page)} aria-label={tr('新建路径策略')} data-surface>
      <form
        className={p.form}
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        {formError && (
          <p role="alert" className={layout.errorText}>
            {formError}
          </p>
        )}
        <Step n={1} labelId={ids.subject} label={tr('授权对象')} error={subjectError}>
          <div className={p.line}>
            {types.length > 1 && (
              <fieldset className={p.segments}>
                <legend className="sr-only">{tr('授权对象类型')}</legend>
                {types.map((t) => (
                  <FilterChip
                    key={t}
                    pressed={subjectType === t}
                    onClick={() => {
                      if (t === subjectType) return;
                      setSubjectType(t);
                      setSubject(null);
                      if (t === 'machine') setActions((list) => list.filter((x) => x !== 'manage'));
                      create.reset();
                    }}
                  >
                    {subjectTypeNames[t]}
                  </FilterChip>
                ))}
              </fieldset>
            )}
            <Picker
              value={subject}
              options={subjectOptions}
              placeholder={tr('选择{subject}', { subject: subjectTypeNames[subjectType] })}
              aria-labelledby={ids.subject}
              mono={subjectType !== 'group'}
              invalid={Boolean(subjectError)}
              onChange={(v) => {
                setSubject(v);
                create.reset();
              }}
            />
            {subjectType === 'group' && group && group.group.id === subject && (
              <span className={styles.meta}>
                {tr('{memberCount} 名成员', { memberCount: group.group.member_count })}
                {groupMembers.length > 0 && tr('：{names}', { names: groupMembers.join(tr('、')) })}
              </span>
            )}
          </div>
        </Step>
        <Step n={2} labelId={ids.project} label={tr('项目')} error={projectError}>
          <div className={p.line}>
            <Picker
              value={project}
              options={(projects?.projects ?? []).map((x) => ({ value: x.name, label: x.name }))}
              placeholder={tr('选择项目')}
              aria-labelledby={ids.project}
              mono
              invalid={Boolean(projectError)}
              onChange={(v) => {
                setProject(v);
                create.reset();
              }}
            />
            {projectInfo && (
              <span className={p.envs}>
                {projectInfo.environments.map((e) => (
                  <EnvChip key={e.name} name={e.name} color={e.color} pill />
                ))}
              </span>
            )}
          </div>
        </Step>
        <Step
          n={3}
          labelId={`${ids.scope}-label`}
          label={<label htmlFor={ids.scope}>{tr('授权范围')}</label>}
          error={scopeError}
          hint={SCOPE_HINT}
          hintId={ids.scopeHint}
        >
          <div className={p.line}>
            <Input
              id={ids.scope}
              size="lg"
              mono
              className={p.scope}
              placeholder="prod:/ai/*"
              autoComplete="off"
              value={scope}
              invalid={Boolean(scopeError)}
              aria-describedby={`${ids.scopeHint} ${ids.status}`}
              onChange={(e) => {
                setScopeText(e.target.value);
                create.reset();
              }}
            />
            <span id={ids.status} role="status" className={p.status}>
              {!kind && matches && !scopeError && (
                <>
                  <KeyRound size={14} strokeWidth={2.2} aria-hidden />
                  {tr('匹配 {count} 个密钥', { count: matches.count })}
                </>
              )}
              {settledResource && settledResource.kind === kind && resourceMatches && !scopeError && (
                <>
                  <KeyRound size={14} strokeWidth={2.2} aria-hidden />
                  {settledResource.name === '*'
                    ? tr('{name}（{count}）', {
                        name: resourceWords[kind].all,
                        count: resourceMatches.length,
                      })
                    : resourceWords[kind].matched(1)}
                </>
              )}
            </span>
          </div>
        </Step>
        <Step n={4} labelId={ids.actions} label={tr('动作权限')} error={actionsError} group>
          <div className={p.actions}>
            {actionChoices.map((a) => {
              const checked = actions.includes(a.id);
              return (
                <div key={a.id} className={clsx(p.action, checked && p.actionOn)}>
                  <Checkbox
                    checked={checked}
                    onCheckedChange={(c) => {
                      create.reset();
                      setActions((list) => (c ? [...list, a.id] : list.filter((x) => x !== a.id)));
                    }}
                    label={
                      <span className={p.actionText}>
                        <span className={styles.name}>{a.label}</span>
                        <span className={styles.meta}>{a.hint}</span>
                      </span>
                    }
                  />
                </div>
              );
            })}
          </div>
        </Step>
        <Step
          n={5}
          labelId={ids.term}
          label={tr('有效期')}
          error={untilError ?? singleUseError}
          hint={
            term === 'forever' && !singleUse
              ? undefined
              : tr('到期或使用后自动收回，同时列在「临时授权」标签页')
          }
          group
        >
          <div className={p.line}>
            <div className={p.segments}>
              {termChoices.map((t) => (
                <FilterChip
                  key={t.id}
                  pressed={term === t.id}
                  onClick={() => {
                    create.reset();
                    setTerm(t.id);
                  }}
                >
                  {t.label}
                </FilterChip>
              ))}
            </div>
            {term === 'custom' && (
              <Input
                id={ids.until}
                type="datetime-local"
                aria-label={tr('到期时间')}
                invalid={Boolean(untilError)}
                value={until}
                onChange={(e) => {
                  create.reset();
                  setUntil(e.target.value);
                }}
              />
            )}
          </div>
          <Checkbox
            checked={singleUse}
            onCheckedChange={(c) => {
              create.reset();
              setSingleUse(c === true);
            }}
            label={
              <span className={p.actionText}>
                <span className={styles.name}>{tr('单次有效')}</span>
                <span className={styles.meta}>{tr('范围内每个对象只能使用一次，都用过后自动收回')}</span>
              </span>
            }
          />
        </Step>
        <div className={p.foot}>
          <span className={layout.spacer} />
          <Link to="/o/$org/members/policies" params={{ org }} className={buttonClass({ size: 'lg' })}>
            {tr('取消')}
          </Link>
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            {tr('保存')}
          </Button>
        </div>
      </form>
      {kind ? (
        <ResourcePanel kind={kind} names={settledResource?.kind === kind ? resourceMatches : undefined} />
      ) : (
        <MatchPanel
          count={matches?.count}
          keys={matches?.keys ?? []}
          env={settledScope && settledScope.env !== '*' ? settledScope.env : undefined}
          envOrder={matches?.environments ?? envNames}
          color={envColor}
        />
      )}
      <ConfirmDialog
        open={blocker.status === 'blocked'}
        onOpenChange={(o) => {
          if (!o && blocker.status === 'blocked') blocker.reset();
        }}
        title={tr('放弃未保存的路径策略？')}
        description={tr('已填写的内容不会保存')}
        confirmLabel={tr('放弃')}
        onConfirm={() => blocker.status === 'blocked' && blocker.proceed()}
      />
    </section>
  );
}

/** One numbered step of the form. */
function Step({
  n,
  labelId,
  label,
  hint,
  hintId,
  error,
  group,
  children,
}: {
  n: number;
  labelId: string;
  label: ReactNode;
  hint?: string;
  hintId?: string;
  error?: string;
  /** Wraps the step in a fieldset, for a set of checkboxes. */
  group?: boolean;
  children: ReactNode;
}) {
  const head = (
    <>
      <span className={p.stepNumber} aria-hidden>
        {n}
      </span>
      {label}
    </>
  );
  const body = (
    <div className={p.stepBody}>
      {children}
      {error ? (
        <p id={hintId} className={fieldStyles.error}>
          {error}
        </p>
      ) : (
        hint && (
          <p id={hintId} className={fieldStyles.hint}>
            {hint}
          </p>
        )
      )}
    </div>
  );
  if (group) {
    return (
      <fieldset className={p.step}>
        <legend className={clsx(fieldStyles.label, p.stepLabel)}>{head}</legend>
        {body}
      </fieldset>
    );
  }
  return (
    <div className={p.step}>
      <span id={labelId} className={clsx(fieldStyles.label, p.stepLabel)}>
        {head}
      </span>
      {body}
    </div>
  );
}

/** The KMS keys, certificates, templates or connections a kms:, cert:, tpl: or db: scope matches. */
function ResourcePanel({ kind, names }: { kind: ResourceKind; names: string[] | undefined }) {
  const titleId = useId();
  const w = resourceWords[kind];
  return (
    <aside className={p.panel} aria-labelledby={titleId}>
      <div className={p.panelHead}>
        <h2 id={titleId} className={p.panelTitle}>
          {names === undefined ? w.matching : w.matched(names.length)}
        </h2>
      </div>
      {!names || names.length === 0 ? (
        <span className={styles.none}>{EMPTY}</span>
      ) : (
        <ul className={p.keys}>
          {names.map((n) => (
            <li key={n} className={p.key}>
              {n}
            </li>
          ))}
        </ul>
      )}
    </aside>
  );
}

/** The keys the scope matches, grouped by environment when it spans several. */
function MatchPanel({
  count,
  keys,
  env,
  envOrder,
  color,
}: {
  count: number | undefined;
  keys: ScopeMatch[];
  env?: string;
  envOrder: string[];
  color: (env: string) => string;
}) {
  const titleId = useId();
  const byEnv = envOrder
    .map((e) => ({ env: e, keys: keys.filter((k) => k.environment === e) }))
    .filter((x) => x.keys.length > 0);
  const list = (items: ScopeMatch[]) => (
    <ul className={p.keys}>
      {items.map((k) => (
        <li key={`${k.environment}:${k.folder}/${k.key}`} className={p.key}>
          <span className={styles.none}>{k.folder === '/' ? '/' : `${k.folder}/`}</span>
          {k.key}
        </li>
      ))}
    </ul>
  );
  return (
    <aside className={p.panel} aria-labelledby={titleId}>
      <div className={p.panelHead}>
        <h2 id={titleId} className={p.panelTitle}>
          {count === undefined ? tr('匹配的密钥') : tr('匹配 {count} 个密钥', { count })}
        </h2>
        <span className={layout.spacer} />
        {env && <EnvChip name={env} color={color(env)} pill />}
        {count !== undefined && !env && <Tag variant="outline">{tr('全部环境')}</Tag>}
      </div>
      {count === undefined || count === 0 ? (
        <span className={styles.none}>{EMPTY}</span>
      ) : env ? (
        list(keys)
      ) : (
        byEnv.map((g) => (
          <div key={g.env} className={p.envGroup}>
            <EnvChip name={g.env} color={color(g.env)} pill />
            {list(g.keys)}
          </div>
        ))
      )}
      {count !== undefined && count > keys.length && (
        <span className={styles.meta}>{tr('还有 {count} 个密钥', { count: count - keys.length })}</span>
      )}
    </aside>
  );
}
