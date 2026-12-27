import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useBlocker, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { KeyRound, Plus, SearchX, X } from 'lucide-react';
import { type ReactNode, useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  applyChangesMutation,
  getEnvironmentOptions,
  getProjectOptions,
  getProjectQueryKey,
  listProjectsOptions,
  listProjectsQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Secret, Version } from '@/api/gen/types.gen';
import { invalidateApprovals } from '@/features/approvals/access';
import crumbs from '@/features/history/shared.module.css';
import { useListState } from '@/features/lists/list';
import { lastEnv } from '@/features/projects/lastEnv';
import { TopBar } from '@/features/shell/TopBar';
import { tr, trNode } from '@/i18n';
import { errorMessage, fieldErrorMessage, messageFor } from '@/lib/errors';
import { keyPath } from '@/lib/format';
import {
  Button,
  ChangeBar,
  Count,
  defaultEnvColor,
  EmptyState,
  envClass,
  FilterChip,
  IconButton,
  ListSkeleton,
  layout,
  Reveal,
  SearchInput,
  useToast,
} from '@/ui';
import { DeleteEnvDialog, NewEnvDialog } from './EnvDialogs';
import { EnvTabs } from './EnvTabs';
import { DeleteFolderDialog, isInsideFolder, NewFolderDialog } from './FolderDialogs';
import { FolderList } from './FolderList';
import { ImportDialog } from './ImportDialog';
import { Inspector } from './Inspector';
import {
  KeyDeleteConfirm,
  KeyHistoryDialog,
  LocalizeConfirm,
  RollbackConfirm,
  useRefreshKeys,
} from './KeyDialogs';
import { KeyTable, type Row } from './KeyTable';
import { useOffline } from './offline';
import { DeleteProjectDialog, EditProjectDialog, LeaveDialog } from './PageDialogs';
import { ProjectMenu } from './ProjectMenu';
import styles from './ProjectPage.module.css';
import { useReauth } from './Reauth';
import { RefsDialog, type RefsMode } from './RefsDialog';
import { recentProjects } from './recent';
import type { SaveItem } from './SaveConfirm';
import { SaveConfirm } from './SaveConfirm';
import { ShareDialog } from './ShareDialog';
import {
  buildChanges,
  changedDrafts,
  emptyStaged,
  markOf,
  parseLocation,
  type RowIssue,
  type StagedAction,
  stagedReducer,
  validate,
} from './staged';

export interface ProjectPageProps {
  org: string;
  project: string;
  env: string;
  /** Selected folder; undefined shows every key of the environment. */
  folder?: string;
  /** Secret id shown in the inspector. */
  selected?: string;
}

type DialogState =
  | null
  | { type: 'save' }
  | { type: 'import' }
  | { type: 'refs'; mode: RefsMode }
  | { type: 'newEnv' }
  | { type: 'deleteEnv' }
  | { type: 'newFolder' }
  | { type: 'deleteFolder'; path: string }
  | { type: 'deleteKey'; secret: Secret }
  | { type: 'share'; secret: Secret }
  | { type: 'localize'; secret: Secret }
  | { type: 'history'; secret: Secret }
  | { type: 'rollback'; secret: Secret; version: Version }
  | { type: 'deleteProject' }
  | { type: 'describeProject' };

/** The project page: environment tabs, folders, keys with unsaved changes, and the inspector. */
export function ProjectPage(props: ProjectPageProps) {
  // A new environment starts with no unsaved changes.
  return <EnvPage key={`${props.project}\u0000${props.env}`} {...props} />;
}

const fieldOf = (field: string): RowIssue['field'] =>
  field === '' || field === 'key' || field === 'folder' ? 'key' : 'value';

function EnvPage({
  org,
  project: projectName,
  env: envName,
  folder: folderParam,
  selected,
}: ProjectPageProps) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const refresh = useRefreshKeys();
  const offline = useOffline();
  const { guard, dialog: reauthDialog } = useReauth();

  const { data: project } = useQuery(getProjectOptions({ path: { org, project: projectName } }));
  const { data: view } = useQuery({
    ...getEnvironmentOptions({ path: { org, project: projectName, env: envName } }),
    refetchInterval: offline ? 5_000 : false,
  });
  const { data: list } = useQuery(listProjectsOptions({ path: { org } }));

  const [staged, dispatchRaw] = useReducer(stagedReducer, emptyStaged);
  const [serverIssues, setServerIssues] = useState<Record<string, RowIssue>>({});
  const [dialog, setDialog] = useState<DialogState>(null);
  const [filter, setFilter] = useState<'all' | 'changed'>('all');
  // The search text lives in the address too, so a reload keeps it.
  const searchState = useListState();
  const [query, setQuery] = useState(searchState.q);
  const [saveError, setSaveError] = useState<ReactNode>();
  const [note, setNote] = useState('');
  // The request the last save to a protected environment became.
  const [submitted, setSubmitted] = useState<number>();
  const apply = useMutation(applyChangesMutation());

  useEffect(() => {
    lastEnv.set(org, projectName, envName);
    recentProjects.push(org, projectName);
  }, [org, projectName, envName]);

  const dispatch = useCallback((a: StagedAction) => {
    dispatchRaw(a);
    if (a.type === 'discard') setServerIssues({});
    else if ('id' in a)
      setServerIssues((prev) => {
        if (!prev[a.id]) return prev;
        const next = { ...prev };
        delete next[a.id];
        return next;
      });
  }, []);

  const secrets = useMemo(() => view?.secrets ?? [], [view]);
  const byId = useMemo(() => new Map(secrets.map((s) => [s.id, s])), [secrets]);
  const changed = useMemo(() => changedDrafts(staged, byId), [staged, byId]);
  const clientIssues = useMemo(() => validate(staged, secrets), [staged, secrets]);
  const issues = useMemo(() => ({ ...serverIssues, ...clientIssues }), [serverIssues, clientIssues]);
  const count = changed.length;

  // Leaving the environment (or closing the tab) with unsaved changes asks first.
  const leaving = useRef(false);
  const countRef = useRef(count);
  countRef.current = count;
  const blocker = useBlocker({
    shouldBlockFn: ({ current, next }) =>
      !leaving.current && countRef.current > 0 && current.pathname !== next.pathname,
    enableBeforeUnload: () => !leaving.current && countRef.current > 0,
    withResolver: true,
  });

  if (!project || !view)
    return (
      <>
        <TopBar org={org} title={projectName} />
        <div className={clsx(layout.island, styles.loading)}>
          <ListSkeleton rows={8} />
        </div>
      </>
    );

  const env = view.environment;
  const folder =
    folderParam !== undefined && view.folders.some((f) => f.path === folderParam) ? folderParam : undefined;
  const target = folder ?? '/';
  const canWrite = view.folders.find((f) => f.path === target)?.can.write ?? false;
  const canCreateFolder = view.folders.some((f) => f.can.write);

  const go = (search: { folder?: string; key?: string }) =>
    void navigate({
      to: '/o/$org/projects/$project/e/$env',
      params: { org, project: projectName, env: envName },
      search: { ...search, q: query || undefined },
    });

  const colorOf = (p: string, e: string) =>
    list?.projects.find((x) => x.name === p)?.environments.find((x) => x.name === e)?.color ??
    (p === projectName ? project.environments.find((x) => x.name === e)?.color : undefined) ??
    defaultEnvColor(e);

  // Rows of the folder: new keys first, then existing keys.
  const inView = (f: string) => folder === undefined || f === folder;
  const fresh: Row[] = Object.values(staged.drafts)
    .filter((d) => !d.secretId && inView(d.folder))
    .sort((a, b) => b.seq - a.seq)
    .map((d) => ({ id: d.id, draft: d, mark: 'added' }));
  const existing: Row[] = secrets
    .filter((s) => inView(s.folder))
    .map((s) => {
      const d = staged.drafts[s.id];
      return { id: s.id, secret: s, draft: d, mark: markOf(d, s) };
    });
  const all = [...fresh, ...existing];
  const q = query.trim().toLowerCase();
  const rows = all.filter(
    (r) =>
      (filter === 'all' || r.mark) &&
      (!r.secret || !q || (r.draft?.key ?? r.secret.key).toLowerCase().includes(q)),
  );
  const changedHere = all.filter((r) => r.mark).length;

  const selectedSecret = selected ? byId.get(selected) : undefined;

  const addRow = () => {
    setFilter('all');
    dispatch({ type: 'add', folder: target });
  };

  // Saving ------------------------------------------------------------------
  const saveItems: SaveItem[] = changed.map((d) => {
    const s = d.secretId ? byId.get(d.secretId) : undefined;
    return {
      id: d.id,
      path: keyPath(s?.folder ?? d.folder, s && d.deleted ? s.key : d.key),
      key: s?.key ?? d.key,
      op: !s ? 'create' : d.deleted ? 'delete' : 'update',
      secretId: s?.id,
      referrers: s?.referrer_count ?? 0,
    };
  });

  const reload = () => {
    dispatch({ type: 'discard' });
    setDialog(null);
    setSaveError(undefined);
    void refresh();
  };

  const save = () => {
    const { changes, rows: rowIds } = buildChanges(staged, secrets);
    setSaveError(undefined);
    apply.mutate(
      {
        path: { org, project: projectName, env: envName },
        body: { changes, note: env.protected ? note.trim() : undefined },
      },
      {
        onSuccess: (out) => {
          const removed = selected && changed.some((d) => d.secretId === selected && d.deleted);
          dispatch({ type: 'discard' });
          setDialog(null);
          setNote('');
          if (out.approval) {
            // Nothing changed yet: the keys keep their values until approved.
            setSubmitted(out.approval.number);
            toast(tr('已提交审批 #{number}', { number: out.approval.number }));
            void invalidateApprovals(qc, org);
          } else {
            toast(tr('已保存 {count} 项改动', { count: changes.length }));
            if (removed) go({ folder });
          }
          void refresh();
        },
        onError: (err) => {
          if (err instanceof ApiError) {
            if (err.code === 'stale' || err.fields.some((f) => f.code === 'stale')) {
              setSaveError(
                <span className={styles.saveError}>
                  {messageFor('stale')}
                  <Button variant="link" onClick={reload}>
                    {tr('重新加载')}
                  </Button>
                </span>,
              );
              return;
            }
            const mapped: Record<string, RowIssue> = {};
            const lines: string[] = [];
            for (const f of err.fields) {
              const loc = parseLocation(f.location);
              const id = loc ? rowIds[loc.index] : undefined;
              if (!loc || !id) continue;
              const message = fieldErrorMessage(f);
              mapped[id] = { field: fieldOf(loc.field), message };
              const item = saveItems.find((i) => i.id === id);
              lines.push(tr('{label}：{text}', { label: item?.path ?? '', text: message }));
            }
            if (lines.length) {
              setServerIssues(mapped);
              setSaveError(
                <span className={styles.saveLines}>
                  {lines.map((l) => (
                    <span key={l}>{l}</span>
                  ))}
                </span>,
              );
              return;
            }
          }
          setSaveError(errorMessage(err));
        },
      },
    );
  };

  // Leaving after a deletion does not ask about unsaved changes.
  const leaveTo = (fn: () => void) => {
    leaving.current = true;
    fn();
  };

  const d = dialog;
  return (
    <>
      <TopBar
        org={org}
        title={
          <>
            <Link to="/o/$org/projects" params={{ org }} className={crumbs.crumb}>
              {tr('密钥')}
            </Link>
            <span className={crumbs.crumbSep} aria-hidden>
              /
            </span>
            <ProjectMenu
              org={org}
              name={project.name}
              displayName={project.display_name}
              canDelete={project.can.delete}
              onDelete={() => setDialog({ type: 'deleteProject' })}
              onEdit={project.can.update ? () => setDialog({ type: 'describeProject' }) : undefined}
            />
          </>
        }
      />
      <Reveal show={submitted !== undefined}>
        <div role="status" className={styles.submitted}>
          <strong>{tr('已提交审批')}</strong>
          <span>{tr('改动经批准后生效')}</span>
          <Link
            to="/o/$org/approvals/$number"
            params={{ org, number: String(submitted ?? '') }}
            className={styles.submittedLink}
          >
            {tr('查看请求 #{submitted}', { submitted })}
          </Link>
          <span className={layout.spacer} />
          <IconButton size="sm" label={tr('关闭')} onClick={() => setSubmitted(undefined)}>
            <X size={15} aria-hidden />
          </IconButton>
        </div>
      </Reveal>
      <div className={styles.page}>
        <EnvTabs
          org={org}
          project={projectName}
          environments={project.environments}
          current={envName}
          canCreate={project.can.manage_environments}
          canDelete={view.can.delete}
          onCreate={() => setDialog({ type: 'newEnv' })}
          onDelete={() => setDialog({ type: 'deleteEnv' })}
        />
        <div className={styles.row}>
          <section
            className={clsx(styles.panel, envClass(env.color))}
            aria-label={tr('环境 {name}', { name: env.name })}
            data-surface
            data-surface-env={env.color}
          >
            <FolderList
              org={org}
              project={projectName}
              env={envName}
              folders={view.folders}
              total={secrets.length}
              current={folder}
              canCreate={canCreateFolder}
              onCreate={() => setDialog({ type: 'newFolder' })}
              onDelete={(path) => setDialog({ type: 'deleteFolder', path })}
            />
            <div className={styles.main} data-tab-content>
              <div className={styles.toolbar}>
                <h2 className={clsx(styles.folderTitle, folder === undefined && styles.folderAll)}>
                  {folder ?? tr('全部')}
                </h2>
                <FilterChip pressed={filter === 'all'} onClick={() => setFilter('all')}>
                  {trNode('全部（{count}）', { count: <Count value={all.length} /> })}
                </FilterChip>
                <FilterChip pressed={filter === 'changed'} onClick={() => setFilter('changed')}>
                  {trNode('有改动（{count}）', { count: <Count value={changedHere} /> })}
                </FilterChip>
                <span className={layout.spacer} />
                <SearchInput
                  className={styles.filterInput}
                  aria-label={tr('筛选键名')}
                  placeholder={tr('筛选键名')}
                  value={query}
                  onChange={(e) => {
                    setQuery(e.target.value);
                    searchState.setQuery(e.target.value);
                  }}
                />
                {canWrite && (
                  <>
                    <Button onClick={() => setDialog({ type: 'import' })}>{tr('导入')}</Button>
                    <Button onClick={() => setDialog({ type: 'refs', mode: { kind: 'add' } })}>
                      {tr('引用')}
                    </Button>
                    <Button
                      variant="primary"
                      icon={<Plus size={15} strokeWidth={2.4} aria-hidden />}
                      onClick={addRow}
                    >
                      {tr('添加密钥')}
                    </Button>
                  </>
                )}
              </div>
              <div className={styles.tableWrap}>
                {rows.length > 0 ? (
                  <KeyTable
                    org={org}
                    rows={rows}
                    showFolder={folder === undefined}
                    selectedId={selectedSecret?.id}
                    issues={issues}
                    fileSizeLimit={view.file_size_limit}
                    onSelect={(id) => go({ folder, key: id })}
                    onShare={(secret) => setDialog({ type: 'share', secret })}
                    dispatch={dispatch}
                  />
                ) : all.length > 0 ? (
                  <EmptyState icon={<SearchX size={22} strokeWidth={1.8} />} title={tr('暂无匹配的密钥')} />
                ) : (
                  <EmptyState
                    icon={<KeyRound size={22} strokeWidth={1.8} />}
                    title={tr('暂无密钥')}
                    action={
                      canWrite && (
                        <Button variant="primary" onClick={addRow}>
                          {tr('添加密钥')}
                        </Button>
                      )
                    }
                  />
                )}
              </div>
              <ChangeBar
                count={count}
                blocked={Object.keys(clientIssues).length > 0}
                review={env.protected}
                onDiscard={() => dispatch({ type: 'discard' })}
                onSave={() => {
                  setSaveError(undefined);
                  setDialog({ type: 'save' });
                }}
              />
            </div>
          </section>
          {/* The inspector slides in beside the panel, which narrows to make room. */}
          <Reveal show={Boolean(selectedSecret)} sideways gap={8}>
            {selectedSecret && (
              <Inspector
                key={selectedSecret.id}
                org={org}
                env={env}
                secret={selectedSecret}
                draft={staged.drafts[selectedSecret.id]}
                colorOf={colorOf}
                onClose={() => go({ folder })}
                onDelete={() => setDialog({ type: 'deleteKey', secret: selectedSecret })}
                onUndoDelete={() =>
                  dispatch({ type: 'undelete', id: selectedSecret.id, secret: selectedSecret })
                }
                onReplaceSource={() =>
                  setDialog({ type: 'refs', mode: { kind: 'replace', secret: selectedSecret } })
                }
                onLocalize={() => setDialog({ type: 'localize', secret: selectedSecret })}
                onHistory={() => setDialog({ type: 'history', secret: selectedSecret })}
                onRollback={(version) => setDialog({ type: 'rollback', secret: selectedSecret, version })}
              />
            )}
          </Reveal>
        </div>
      </div>
      <SaveConfirm
        open={d?.type === 'save'}
        onOpenChange={(o) => !o && setDialog(null)}
        org={org}
        env={envName}
        items={saveItems}
        pending={apply.isPending}
        error={saveError}
        onConfirm={save}
        review={env.protected ? { note, onNoteChange: setNote } : undefined}
      />
      <ImportDialog
        open={d?.type === 'import'}
        onOpenChange={(o) => !o && setDialog(null)}
        env={envName}
        folder={target}
        secrets={secrets}
        staged={staged}
        onImport={(entries) => dispatch({ type: 'import', folder: target, entries, secrets })}
      />
      <RefsDialog
        open={d?.type === 'refs'}
        onOpenChange={(o) => !o && setDialog(null)}
        org={org}
        project={projectName}
        env={env}
        folder={target}
        mode={d?.type === 'refs' ? d.mode : { kind: 'add' }}
        secrets={secrets}
        staged={staged}
        onAdd={(items) =>
          dispatch({
            type: 'addMany',
            items: items.map((i) => ({
              folder: target,
              key: i.key,
              value: { kind: 'ref', source: i.source },
            })),
          })
        }
        onReplace={(secret, source) =>
          dispatch({ type: 'edit', id: secret.id, secret, value: { kind: 'ref', source } })
        }
      />
      <ShareDialog org={org} secret={d?.type === 'share' ? d.secret : null} onClose={() => setDialog(null)} />
      <KeyDeleteConfirm
        secret={d?.type === 'deleteKey' ? d.secret : null}
        onOpenChange={(o) => !o && setDialog(null)}
        onConfirm={(secret) => dispatch({ type: 'delete', secret })}
      />
      <LocalizeConfirm
        secret={d?.type === 'localize' ? d.secret : null}
        onOpenChange={(o) => !o && setDialog(null)}
        onConfirm={(secret) => dispatch({ type: 'edit', id: secret.id, secret, value: { kind: 'localize' } })}
      />
      <KeyHistoryDialog
        org={org}
        env={env}
        secret={d?.type === 'history' ? d.secret : null}
        staged={d?.type === 'history' && Boolean(staged.drafts[d.secret.id])}
        onOpenChange={(o) => !o && setDialog(null)}
        onRollback={(version) =>
          d?.type === 'history' && setDialog({ type: 'rollback', secret: d.secret, version })
        }
      />
      <RollbackConfirm
        org={org}
        secret={d?.type === 'rollback' ? d.secret : null}
        version={d?.type === 'rollback' ? d.version : null}
        onOpenChange={(o) => !o && setDialog(null)}
        onDone={() => void refresh()}
        review={env.protected}
      />
      {project.can.manage_environments && (
        <NewEnvDialog
          open={d?.type === 'newEnv'}
          onOpenChange={(o) => !o && setDialog(null)}
          org={org}
          project={project}
          onCreated={(created) => {
            toast(tr('已新建环境 {name}', { name: created.name }));
            void refresh();
            void navigate({
              to: '/o/$org/projects/$project/e/$env',
              params: { org, project: projectName, env: created.name },
            });
          }}
        />
      )}
      <DeleteEnvDialog
        open={d?.type === 'deleteEnv'}
        onOpenChange={(o) => !o && setDialog(null)}
        org={org}
        project={projectName}
        view={view}
        guard={guard}
        onDeleted={() => {
          setDialog(null);
          toast(tr('已删除环境 {envName}', { envName }));
          qc.removeQueries({ queryKey: getProjectQueryKey({ path: { org, project: projectName } }) });
          void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
          leaveTo(
            () => void navigate({ to: '/o/$org/projects/$project', params: { org, project: projectName } }),
          );
        }}
      />
      {canCreateFolder && (
        <NewFolderDialog
          open={d?.type === 'newFolder'}
          onOpenChange={(o) => !o && setDialog(null)}
          org={org}
          project={projectName}
          env={env}
          folders={view.folders}
          defaultParent={target}
          onCreated={(path) => {
            toast(tr('已新建文件夹 {path}', { path }));
            void refresh();
            go({ folder: path });
          }}
        />
      )}
      <DeleteFolderDialog
        open={d?.type === 'deleteFolder'}
        onOpenChange={(o) => !o && setDialog(null)}
        org={org}
        project={projectName}
        env={envName}
        path={d?.type === 'deleteFolder' ? d.path : ''}
        folders={view.folders}
        guard={guard}
        onDeleted={(path) => {
          setDialog(null);
          toast(tr('已删除文件夹 {path}', { path }));
          dispatch({
            type: 'drop',
            ids: Object.values(staged.drafts)
              .filter((x) => isInsideFolder(x.folder, path))
              .map((x) => x.id),
          });
          void refresh();
          if (folder && isInsideFolder(folder, path)) go({});
        }}
      />
      <EditProjectDialog
        open={d?.type === 'describeProject'}
        onOpenChange={(o) => !o && setDialog(null)}
        org={org}
        project={project}
      />
      <DeleteProjectDialog
        open={d?.type === 'deleteProject'}
        onOpenChange={(o) => !o && setDialog(null)}
        org={org}
        project={project}
        guard={guard}
        onDeleted={() => {
          setDialog(null);
          toast(tr('已删除项目 {projectName}', { projectName }));
          recentProjects.remove(org, projectName);
          qc.removeQueries({ queryKey: getProjectQueryKey({ path: { org, project: projectName } }) });
          void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
          leaveTo(() => void navigate({ to: '/o/$org/projects', params: { org } }));
        }}
      />
      {reauthDialog}
      <LeaveDialog
        open={blocker.status === 'blocked'}
        count={count}
        env={envName}
        onStay={() => blocker.reset?.()}
        onLeave={() => blocker.proceed?.()}
      />
    </>
  );
}
