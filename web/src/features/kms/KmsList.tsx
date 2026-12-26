import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { ShieldCheck } from 'lucide-react';
import { type MouseEvent, useState } from 'react';
import { listKmsKeysOptions, listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { ProjectPicker, type Selection } from '@/features/project/ProjectPicker';
import { tr } from '@/i18n';
import { EMPTY, relativeTime } from '@/lib/format';
import { Button, EmptyState, layout, Tag } from '@/ui';
import { KeyDialog } from './KeyDialog';
import styles from './Kms.module.css';
import { algorithmLabel, purposeLabels } from './labels';

/** KMS: the keys of the selected projects, every project by default. */
export function KmsList({
  org,
  selection,
  onSelect,
}: {
  org: string;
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
  const list = useList(keys, (k) => [k.name, k.description, k.project]);
  const navigate = useNavigate();
  // The whole row opens the key; links and buttons in it keep their own target.
  const onRowClick = (e: MouseEvent, project: string, key: string) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void navigate({ to: '/o/$org/kms/$project/$key', params: { org, project, key } });
  };
  const [adding, setAdding] = useState(false);

  const add = creatable.length > 0 && (
    <Button variant="primary" onClick={() => setAdding(true)}>
      {tr('新建密钥||kms')}
    </Button>
  );

  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tr('KMS 密钥')} data-surface>
      <div className={styles.frameHead}>
        <ProjectPicker projects={visible} value={selection} onChange={onSelect} />
        {keys.length > 0 && (
          <ListSearch inline label={tr('搜索 KMS 密钥')} value={list.q} onChange={list.setQuery} />
        )}
        <span className={layout.spacer} />
        {keys.length > 0 && add}
      </div>
      {!isPending && keys.length === 0 ? (
        <EmptyState
          icon={<ShieldCheck size={22} strokeWidth={1.6} />}
          title={tr('暂无 KMS 密钥')}
          action={add || undefined}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                {many && <th scope="col">{tr('项目')}</th>}
                <th scope="col">{tr('名称')}</th>
                <th scope="col">{tr('用途')}</th>
                <th scope="col">{tr('算法')}</th>
                <th scope="col">{tr('审批保护')}</th>
                <th scope="col">{tr('最近使用')}</th>
              </tr>
            </thead>
            <tbody>
              {list.rows.map((k) => (
                <tr
                  key={`${k.project}/${k.name}`}
                  className={layout.rowLink}
                  onClick={(e) => onRowClick(e, k.project, k.name)}
                >
                  {many && <td className={styles.project}>{k.project}</td>}
                  <th scope="row">
                    <Link
                      to="/o/$org/kms/$project/$key"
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
                  <td className={k.protected ? undefined : styles.none}>
                    {k.protected ? <Tag variant="ink">{tr('受保护')}</Tag> : EMPTY}
                  </td>
                  <td className={k.last_used_at ? undefined : styles.none}>
                    {k.last_used_at ? relativeTime(k.last_used_at) : EMPTY}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <ListPager page={list.current} pages={list.pages} onPage={list.setPage} />
        </div>
      )}
      <KeyDialog
        org={org}
        open={adding}
        projects={creatable}
        defaultProject={names.find((p) => creatable.includes(p)) ?? creatable[0]}
        onOpenChange={setAdding}
      />
    </section>
  );
}
