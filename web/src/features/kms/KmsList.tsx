import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { ShieldCheck } from 'lucide-react';
import { useState } from 'react';
import { listKmsKeysOptions, listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { EMPTY, relativeTime } from '@/lib/format';
import { Button, EmptyState, layout, Tag } from '@/ui';
import { KeyDialog } from './KeyDialog';
import styles from './Kms.module.css';
import { algorithmLabel, purposeLabels } from './labels';
import { ProjectPicker, type Selection } from './ProjectPicker';

/** The KMS keys of the selected projects; the current project by default. */
export function KmsList({
  org,
  project,
  selection,
  onSelect,
}: {
  org: string;
  /** The project whose page this is. */
  project: string;
  selection: Selection;
  onSelect: (next: Selection) => void;
}) {
  const { data: projectList } = useQuery(listProjectsOptions({ path: { org } }));
  const visible = (projectList?.projects ?? []).filter((p) => p.kms).map((p) => p.name);
  const creatable = (projectList?.projects ?? []).filter((p) => p.create_kms_key).map((p) => p.name);
  const names = selection.all ? [] : selection.projects;
  const { data, isPending } = useQuery(listKmsKeysOptions({ path: { org }, query: { project: names } }));
  const keys = data?.keys ?? [];
  const many = selection.all || names.length > 1;
  const [adding, setAdding] = useState(false);

  const add = creatable.length > 0 && (
    <Button variant="primary" onClick={() => setAdding(true)}>
      新建密钥
    </Button>
  );

  return (
    <section className={clsx(layout.island, styles.frame)} aria-label="KMS 密钥" data-surface>
      <div className={styles.frameHead}>
        <ProjectPicker
          projects={visible.length ? visible : [project]}
          value={selection}
          onChange={onSelect}
        />
        <span className={layout.spacer} />
        {keys.length > 0 && add}
      </div>

      {!isPending && keys.length === 0 ? (
        <EmptyState
          icon={<ShieldCheck size={22} strokeWidth={1.6} />}
          title="暂无 KMS 密钥"
          text="签名私钥与加密密钥保存在服务端，调用方只提交摘要或数据"
          action={add || undefined}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                {many && <th scope="col">项目</th>}
                <th scope="col">名称</th>
                <th scope="col">用途</th>
                <th scope="col">算法</th>
                <th scope="col">最近使用</th>
              </tr>
            </thead>
            <tbody>
              {keys.map((k) => (
                <tr key={`${k.project}/${k.name}`}>
                  {many && <td className={styles.project}>{k.project}</td>}
                  <th scope="row">
                    <Link
                      to="/o/$org/projects/$project/kms/$key"
                      params={{ org, project: k.project, key: k.name }}
                      className={styles.name}
                    >
                      {k.name}
                    </Link>
                    {k.description && <span className={styles.description}>{k.description}</span>}
                  </th>
                  <td>
                    <Tag variant="outline">{purposeLabels[k.purpose]}</Tag>
                  </td>
                  <td className={styles.value}>{algorithmLabel(k.algorithm)}</td>
                  <td className={k.last_used_at ? undefined : styles.none}>
                    {k.last_used_at ? relativeTime(k.last_used_at) : EMPTY}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <KeyDialog
        org={org}
        open={adding}
        projects={creatable}
        defaultProject={creatable.includes(project) ? project : creatable[0]}
        onOpenChange={setAdding}
      />
    </section>
  );
}
