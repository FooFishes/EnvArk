import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type KeyboardEvent, useEffect, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  createGroupMutation,
  listMembersOptions,
  updateGroupMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { GroupDetailOutputBody } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { isImeKey } from '@/lib/ime';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, layout, useToast } from '@/ui';
import { invalidateMembers, useMembersAccess } from './access';
import { memberError, memberFieldError } from './errors';
import styles from './Members.module.css';
import { UserSuggest } from './UserSuggest';
import { Chip } from './ui';

const NAME_HINT = tr('1 至 64 个字符');

function nameProblem(name: string): string | undefined {
  const n = [...name.trim()].length;
  if (n === 0) return tr('名称不能为空');
  if (n > 64) return tr('名称最多 64 个字符');
  return undefined;
}

function nameServerError(err: unknown): string | undefined {
  if (err instanceof ApiError && err.code === 'name_taken') return tr('名称已被占用');
  return memberFieldError(err, 'body.name');
}

/** 新建用户组: a name and the first members. */
export function NewGroupDialog({
  org,
  open,
  onOpenChange,
  onCreated,
}: {
  org: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (group: GroupDetailOutputBody) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const access = useMembersAccess(org);
  const { data: members } = useQuery({
    ...listMembersOptions({ path: { org } }),
    enabled: open && access.users !== 'none',
  });
  const [name, setName] = useState('');
  const [chosen, setChosen] = useState<string[]>([]);
  const [draft, setDraft] = useState('');
  const [problem, setProblem] = useState<string>();
  const [memberProblem, setMemberProblem] = useState<string>();

  const create = useMutation({
    ...createGroupMutation(),
    onSuccess: (g) => {
      void invalidateMembers(qc);
      close();
      toast(tr('已新建用户组 {name}', { name: g.group.name }));
      onCreated(g);
    },
  });

  function close() {
    onOpenChange(false);
    setName('');
    setChosen([]);
    setDraft('');
    setProblem(undefined);
    setMemberProblem(undefined);
    create.reset();
  }

  const known = members?.members.map((m) => m.username);
  const suggestions = (known ?? []).filter((u) => !chosen.includes(u));

  /** Adds a typed or picked username; false when it is not a user of the organization. */
  function add(username: string): boolean {
    const u = username.trim();
    if (!u) return true;
    const match = known?.find((k) => k.toLowerCase() === u.toLowerCase());
    if (known && !match) {
      setMemberProblem(tr('{u} 不是本组织的用户', { u }));
      return false;
    }
    const final = match ?? u;
    if (!chosen.includes(final)) setChosen([...chosen, final]);
    setDraft('');
    setMemberProblem(undefined);
    return true;
  }

  const onDraftKey = (e: KeyboardEvent<HTMLInputElement>) => {
    // Enter that takes a candidate word is for the input method.
    if (isImeKey(e)) return;
    if (e.key === 'Enter' && draft.trim()) {
      // Enter adds the member; it does not submit the dialog.
      e.preventDefault();
      add(draft);
    }
    if (e.key === 'Backspace' && !draft && chosen.length) setChosen(chosen.slice(0, -1));
  };

  const submit = () => {
    const p = nameProblem(name);
    setProblem(p);
    if (p || !add(draft)) return;
    const members = draft.trim() ? [...chosen, draft.trim()] : chosen;
    create.mutate({
      path: { org },
      body: { name: name.trim(), members: members.length ? members : undefined },
    });
  };

  const nameError = problem ?? nameServerError(create.error);
  const membersError = memberProblem ?? memberFieldError(create.error, 'body.members');
  const formError =
    create.error && !nameServerError(create.error) && !membersError ? memberError(create.error) : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={tr('新建用户组')}
      width={500}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            {tr('新建')}
          </Button>
        </>
      }
    >
      <div className={styles.dialogBody}>
        {formError && (
          <p role="alert" className={layout.errorText}>
            {formError}
          </p>
        )}
        <Field label={tr('名称')} hint={NAME_HINT} error={nameError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              autoFocus
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setProblem(undefined);
                create.reset();
              }}
            />
          )}
        </Field>
        <Field label={tr('成员')} error={membersError}>
          {({ id, describedBy, invalid }) => (
            <div className={styles.chips}>
              {chosen.map((u) => (
                <Chip
                  key={u}
                  removeLabel={tr('移除 {username}', { username: u })}
                  onRemove={() => setChosen(chosen.filter((x) => x !== u))}
                >
                  {u}
                </Chip>
              ))}
              <UserSuggest
                id={id}
                className={styles.chipInput}
                value={draft}
                users={suggestions}
                invalid={invalid}
                aria-describedby={describedBy}
                placeholder={tr('输入用户名')}
                onChange={(v) => {
                  setDraft(v);
                  setMemberProblem(undefined);
                }}
                onPick={(u) => add(u)}
                onKeyDown={onDraftKey}
              />
            </div>
          )}
        </Field>
      </div>
    </Dialog>
  );
}

/** 重命名: changes the name of a user group. */
export function RenameGroupDialog({
  org,
  group,
  open,
  onOpenChange,
}: {
  org: string;
  group: { id: string; name: string; version: string };
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, group);
  const [name, setName] = useState(loaded.name);
  const [problem, setProblem] = useState<string>();
  const update = useMutation({
    ...updateGroupMutation(),
    onSuccess: (g) => {
      void invalidateMembers(qc);
      close();
      toast(tr('已重命名为 {name}', { name: g.group.name }));
    },
  });

  const { reset } = update;
  useEffect(() => {
    if (!open) return;
    setName(loaded.name);
    setProblem(undefined);
    reset();
  }, [open, loaded, reset]);

  function close() {
    onOpenChange(false);
  }

  const submit = () => {
    const p = nameProblem(name);
    setProblem(p);
    if (p) return;
    if (name.trim() === loaded.name) {
      close();
      return;
    }
    update.mutate({ path: { org, group: group.id }, body: { name: name.trim(), version: loaded.version } });
  };

  const nameError = problem ?? nameServerError(update.error);
  const formError = update.error && !nameServerError(update.error) ? memberError(update.error) : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={tr('重命名用户组')}
      width={440}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={update.isPending}>
            {tr('重命名')}
          </Button>
        </>
      }
    >
      <div className={styles.dialogBody}>
        {formError && (
          <p role="alert" className={layout.errorText}>
            {formError}
          </p>
        )}
        <Field label={tr('名称')} hint={NAME_HINT} error={nameError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              autoFocus
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setProblem(undefined);
                update.reset();
              }}
            />
          )}
        </Field>
      </div>
    </Dialog>
  );
}
