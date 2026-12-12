import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useBlocker, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { KeyRound } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import {
  createPolicyMutation,
  getGroupOptions,
  listGroupsOptions,
  listKmsKeysOptions,
  listMachineIdentitiesOptions,
  listMembersOptions,
  listProjectsOptions,
  previewScopeOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { ScopeMatch } from '@/api/gen/types.gen';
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
import { actionInfo, kmsActionInfo, sentence } from './labels';
import styles from './Members.module.css';
import { machineKindLabels } from './machines/labels';
import { Picker } from './Picker';
import p from './PolicyForm.module.css';
import { isKMSScope, parseKMSScope, parseScope } from './scope';
import { useDebounced } from './ui';

type SubjectType = 'user' | 'group' | 'machine';

const subjectTypeNames: Record<SubjectType, string> = { user: '用户', group: '用户组', machine: '机器身份' };

export interface PolicyFormInitial {
  subject_type?: SubjectType;
  /** User, group or machine identity id. */
  subject?: string;
  /** Project name. */
  project?: string;
}

const SCOPE_HINT =
  '按 环境:路径 书写，末尾的 * 匹配该文件夹下的全部密钥与子文件夹；KMS 密钥写作 kms:* 或 kms:密钥名';
const DEFAULT_ACTIONS = ['list', 'read'];
const DEFAULT_KMS_ACTIONS = ['sign'];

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
  const kms = isKMSScope(scope);
  const settledKMS = parseKMSScope(settled);
  const kmsKeys = useQuery({
    ...listKmsKeysOptions({ path: { org }, query: { project: project ? [project] : [] } }),
    enabled: Boolean(project && settledKMS !== null),
  });
  const kmsMatches =
    project && settledKMS !== null
      ? (kmsKeys.data?.keys ?? []).filter((k) => settledKMS === '*' || k.name === settledKMS)
      : undefined;
  const actionChoices = (kms ? kmsActionInfo : actionInfo).filter(
    (a) => !(a.id === 'manage' && subjectType === 'machine'),
  );
  const preview = useQuery({
    ...previewScopeOptions({ path: { org }, query: { project: project ?? '', scope: settled } }),
    enabled: Boolean(project && settledScope),
    placeholderData: keepPreviousData,
  });
  const matches = project && settledScope ? preview.data : undefined;

  const scopeProblem = (text: string): string | undefined => {
    const t = text.trim();
    if (!t) return submitted ? '未填写授权范围' : undefined;
    if (isKMSScope(t)) {
      const name = parseKMSScope(t);
      if (name === null) return memberMessage('invalid_scope');
      if (name !== '*' && project && kmsKeys.data && !kmsKeys.data.keys.some((k) => k.name === name)) {
        return sentence(project, '中没有 KMS 密钥', name);
      }
      return undefined;
    }
    const parsed = parseScope(t);
    if (!parsed) return memberMessage('invalid_scope');
    if (projectInfo && parsed.env !== '*' && !envNames.includes(parsed.env)) {
      return sentence(project ?? '', '中没有环境', parsed.env);
    }
    return undefined;
  };

  const subjectError =
    (submitted && !subject ? '未选择授权对象' : undefined) ??
    memberFieldError(create.error, 'body.subject_id');
  const projectError =
    (submitted && !project ? '未选择项目' : undefined) ?? memberFieldError(create.error, 'body.project');
  // While typing, wait for the pause before judging the scope.
  const scopeError =
    (submitted ? scopeProblem(scope) : settled === scope.trim() ? scopeProblem(settled) : undefined) ??
    memberFieldError(create.error, 'body.scope');
  const actionsError =
    (submitted && actions.length === 0 ? '未勾选动作权限' : undefined) ??
    memberFieldError(create.error, 'body.actions');
  const fieldErrors = Boolean(subjectError || projectError || scopeError || actionsError);
  const formError = create.error && !fieldErrors ? memberError(create.error) : undefined;

  const dirty =
    subjectType !== startType ||
    subject !== (initial.subject ?? null) ||
    project !== (initial.project ?? null) ||
    scope !== '' ||
    actions.join() !== DEFAULT_ACTIONS.join();
  // Switching between a secret scope and a KMS scope swaps the actions offered.
  const setScopeText = (text: string) => {
    if (isKMSScope(text) !== kms) setActions(isKMSScope(text) ? DEFAULT_KMS_ACTIONS : DEFAULT_ACTIONS);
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
    create.mutate(
      {
        path: { org },
        body: { subject_type: subjectType, subject_id: subject, project, scope: scope.trim(), actions },
      },
      {
        onSuccess: () => {
          void invalidateMembers(qc);
          toast('已新建路径策略');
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
    <section className={clsx(layout.island, p.page)} aria-label="新建路径策略" data-surface>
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

        <Step n={1} labelId={ids.subject} label="授权对象" error={subjectError}>
          <div className={p.line}>
            {types.length > 1 && (
              <fieldset className={p.segments}>
                <legend className="sr-only">授权对象类型</legend>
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
              placeholder={`选择${subjectTypeNames[subjectType]}`}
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
                {group.group.member_count} 名成员
                {groupMembers.length > 0 && `：${groupMembers.join('、')}`}
              </span>
            )}
          </div>
        </Step>

        <Step n={2} labelId={ids.project} label="项目" error={projectError}>
          <div className={p.line}>
            <Picker
              value={project}
              options={(projects?.projects ?? []).map((x) => ({ value: x.name, label: x.name }))}
              placeholder="选择项目"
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
          label={<label htmlFor={ids.scope}>授权范围</label>}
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
              {!kms && matches && !scopeError && (
                <>
                  <KeyRound size={14} strokeWidth={2.2} aria-hidden />
                  匹配 {matches.count} 个密钥
                </>
              )}
              {kms && kmsMatches && !scopeError && (
                <>
                  <KeyRound size={14} strokeWidth={2.2} aria-hidden />
                  {settledKMS === '*' ? `全部 KMS 密钥（${kmsMatches.length}）` : '匹配 1 把 KMS 密钥'}
                </>
              )}
            </span>
          </div>
        </Step>

        <Step n={4} labelId={ids.actions} label="动作权限" error={actionsError} group>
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

        <div className={p.foot}>
          <span className={layout.spacer} />
          <Link to="/o/$org/members/policies" params={{ org }} className={buttonClass({ size: 'lg' })}>
            取消
          </Link>
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            保存
          </Button>
        </div>
      </form>

      {kms ? (
        <KMSPanel keys={kmsMatches} />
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
        title="放弃未保存的路径策略？"
        description="已填写的内容不会保存"
        confirmLabel="放弃"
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

/** The KMS keys a kms: scope matches. */
function KMSPanel({ keys }: { keys: { name: string; algorithm: string }[] | undefined }) {
  const titleId = useId();
  return (
    <aside className={p.panel} aria-labelledby={titleId}>
      <div className={p.panelHead}>
        <h2 id={titleId} className={p.panelTitle}>
          {keys === undefined ? '匹配的 KMS 密钥' : `匹配 ${keys.length} 把 KMS 密钥`}
        </h2>
      </div>
      {!keys || keys.length === 0 ? (
        <span className={styles.none}>{EMPTY}</span>
      ) : (
        <ul className={p.keys}>
          {keys.map((k) => (
            <li key={k.name} className={p.key}>
              {k.name}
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
          {count === undefined ? '匹配的密钥' : `匹配 ${count} 个密钥`}
        </h2>
        <span className={layout.spacer} />
        {env && <EnvChip name={env} color={color(env)} pill />}
        {count !== undefined && !env && <Tag variant="outline">全部环境</Tag>}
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
        <span className={styles.meta}>还有 {count - keys.length} 个密钥</span>
      )}
    </aside>
  );
}
