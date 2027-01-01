import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import {
  listAgentsQueryKey,
  listProjectsOptions,
  updateAgentMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { AuthorizedAgent } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, CancelButton, Dialog, layout, useToast } from '@/ui';
import styles from './agents.module.css';
import {
  nothingChosen,
  type Scope,
  ScopeFields,
  sameScope,
  scopeBody,
  scopeOf,
  withinReach,
} from './ScopeFields';

/** Changes what an authorized agent may do; it keeps its connection and the date it ends. */
export function EditAgentDialog({ agent, onClose }: { agent: AuthorizedAgent; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [edited, setEdited] = useState(() => scopeOf(agent));
  const { data } = useQuery(listProjectsOptions({ path: { org: agent.org } }));
  const scope = data ? withinReach(edited, data.projects) : edited;
  const [missing, setMissing] = useState(false);
  const save = useMutation({
    ...updateAgentMutation(),
    onSuccess: () => {
      toast(tr('已修改 {name} 的授权', { name: agent.name }));
      onClose();
    },
    // Also after a refusal: the authorization may have changed or ended elsewhere.
    onSettled: () => qc.invalidateQueries({ queryKey: listAgentsQueryKey() }),
  });
  const change = (next: Scope) => {
    setEdited(next);
    setMissing(false);
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={tr('编辑 {name} 的授权', { name: agent.name })}
      meta={agent.org_name}
      width={560}
      dirty={!sameScope(edited, scopeOf(agent))}
      onSubmit={() => {
        if (nothingChosen(scope)) return setMissing(true);
        save.mutate({ path: { id: agent.id }, body: { ...scopeBody(scope), version: agent.version } });
      }}
      actions={
        <>
          <CancelButton onClick={onClose} />
          <Button type="submit" variant="primary" pending={save.isPending} disabled={!scope.all && !data}>
            {tr('保存')}
          </Button>
        </>
      }
    >
      {save.error && (
        <p role="alert" className={layout.errorText}>
          {errorMessage(save.error)}
        </p>
      )}
      <ScopeFields
        org={agent.org}
        value={scope}
        onChange={change}
        asksWrite={agent.asks_write}
        missing={missing}
      />
      <p className={styles.hint}>
        {agent.asks_write
          ? tr('保存后立即生效；缩小权限时，等你填写或确认的请求一并失效')
          : tr('此 Agent 连接时只申请了读取；要允许写入，需要它重新连接')}
      </p>
    </Dialog>
  );
}
