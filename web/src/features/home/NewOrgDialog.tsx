import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { type FormEvent, useState } from 'react';
import { createOrgMutation, getMeQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import type { MeOutputBody } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { Button, CancelButton, Dialog, Field, Input, layout, useToast } from '@/ui';

const MAX_NAME = 64;

/** 新建组织: only a name; the user becomes its administrator and lands in it. */
export function NewOrgDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState('');
  const [problem, setProblem] = useState<string>();

  const create = useMutation({
    ...createOrgMutation(),
    onSuccess: (org) => {
      // Known at once, so the switcher names the organization as it opens.
      qc.setQueryData<MeOutputBody>(getMeQueryKey(), (me) => me && { ...me, orgs: [...me.orgs, org] });
      void qc.invalidateQueries({ queryKey: getMeQueryKey() });
      close();
      toast(tr('已新建组织 {name}', { name: org.name }));
      void navigate({ to: '/o/$org', params: { org: org.slug } });
    },
  });

  function close() {
    onOpenChange(false);
    setName('');
    setProblem(undefined);
    create.reset();
  }

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const text = name.trim();
    if (!text) return setProblem(tr('组织名称不能为空'));
    if ([...text].length > MAX_NAME) return setProblem(tr('组织名称最多 {max} 个字符', { max: MAX_NAME }));
    create.mutate({ body: { name: text } });
  };

  const fieldError = problem ?? fieldMessage(create.error, 'body.name');
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={tr('新建组织')}
      width={440}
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
      {create.error && !fieldError && (
        <p role="alert" className={layout.errorText}>
          {errorMessage(create.error)}
        </p>
      )}
      <Field label={tr('组织名称')} error={fieldError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            autoFocus
            autoComplete="organization"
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
    </Dialog>
  );
}
