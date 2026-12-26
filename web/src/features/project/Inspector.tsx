import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { CornerDownRight, X } from 'lucide-react';
import { useState } from 'react';
import { getSecretOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { EnvironmentSummary, Secret, Version } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { relativeTime } from '@/lib/format';
import { Button, EnvChip, IconButton, layout, Tag } from '@/ui';
import { RefLink, Stamp } from './bits';
import styles from './Inspector.module.css';
import { SecretValue } from './SecretValue';
import type { Draft } from './staged';

const SHOWN = 3;

const typeLines: Record<Secret['value_type'], string> = {
  text: tr('单行文本'),
  multiline: tr('多行文本'),
  file: tr('小型文件'),
};

/** What a version did: 新增, 修改, 删除, 回滚, 改为引用, 转为本地值. */
export function opLabel(v: Version, previous?: Version): string {
  if (v.op === 'update' && previous) {
    if (v.ref_label && !previous.ref_label) return tr('改为引用');
    if (!v.ref_label && previous.ref_label) return tr('转为本地值');
    if (v.key !== previous.key && v.ref_label === previous.ref_label) return tr('改名');
  }
  return { create: tr('新增'), update: tr('修改'), delete: tr('删除'), rollback: tr('回滚') }[v.op];
}

interface InspectorProps {
  org: string;
  env: EnvironmentSummary;
  secret: Secret;
  draft?: Draft;
  /** Color of an environment of another project, for the environment marks. */
  colorOf: (project: string, env: string) => string;
  onClose: () => void;
  onDelete: () => void;
  onUndoDelete: () => void;
  onReplaceSource: () => void;
  onLocalize: () => void;
  onHistory: () => void;
  onRollback: (version: Version) => void;
}

/** The panel on the right with the selected key: value, source, referrers and versions. */
export function Inspector({
  org,
  env,
  secret: s,
  draft,
  colorOf,
  onClose,
  onDelete,
  onUndoDelete,
  onReplaceSource,
  onLocalize,
  onHistory,
  onRollback,
}: InspectorProps) {
  const { data: detail } = useQuery(getSecretOptions({ path: { org, secret: s.id } }));
  const sourceId = s.ref && !s.ref.broken ? s.ref.secret_id : null;
  const { data: source } = useQuery({
    ...getSecretOptions({ path: { org, secret: sourceId ?? '' } }),
    enabled: Boolean(sourceId),
    retry: false,
  });
  const [allReferrers, setAllReferrers] = useState(false);

  const versions = detail?.versions ?? [];
  const referrers = detail?.referrers ?? [];
  const shownReferrers = allReferrers ? referrers : referrers.slice(0, SHOWN);
  const latestSource = source?.versions[0];
  const staged = Boolean(draft);

  return (
    <aside className={clsx(layout.island, styles.inspector)} aria-label={tr('密钥详情')}>
      <div className={styles.head}>
        <div className={styles.meta}>
          <EnvChip name={env.name} color={env.color} protectedEnv={env.protected} pill />
          <span className={styles.path}>{s.folder}</span>
          <IconButton label={tr('关闭')} size="sm" className={styles.close} onClick={onClose}>
            <X size={15} strokeWidth={2.2} aria-hidden />
          </IconButton>
        </div>
        <h2 className={styles.key}>{s.key}</h2>
        <div className={styles.typeLine}>
          {s.ref ? tr('引用') : typeLines[s.value_type]}
          {s.ref?.broken && <Tag variant="danger">{tr('来源已删除')}</Tag>}
        </div>
      </div>
      <SecretValue org={org} secret={s} />
      {s.ref && (
        <section className={styles.section}>
          <h3 className={layout.sectionLabel}>{tr('来源')}</h3>
          <RefLink
            org={org}
            project={s.ref.project}
            environment={s.ref.environment}
            folder={s.ref.folder}
            keyName={s.ref.key}
            secretId={s.ref.secret_id}
            broken={s.ref.broken}
          />
          <dl className={styles.props}>
            <dt>{tr('项目')}</dt>
            <dd className={styles.mono}>{s.ref.project}</dd>
            <dt>{tr('环境')}</dt>
            <dd>
              <EnvChip name={s.ref.environment} color={colorOf(s.ref.project, s.ref.environment)} pill />
            </dd>
            <dt>{tr('键名')}</dt>
            <dd className={styles.mono}>{s.ref.key}</dd>
          </dl>
        </section>
      )}
      {latestSource && (
        <section className={styles.section}>
          <h3 className={layout.sectionLabel}>{tr('来源的最近修改')}</h3>
          <div className={styles.versionRow}>
            <span className={styles.versionMain}>
              <span className={styles.vnum}>v{latestSource.version}</span>
              <Stamp time={relativeTime(latestSource.at)} by={latestSource.by} />
            </span>
            <span className={layout.muted}>{opLabel(latestSource, source?.versions[1])}</span>
          </div>
        </section>
      )}
      {referrers.length > 0 && (
        <section className={styles.section}>
          <h3 className={layout.sectionLabel}>{tr('被 {count} 处引用', { count: referrers.length })}</h3>
          {shownReferrers.map((r) => (
            <div key={r.secret_id} className={styles.referrer}>
              <span className={styles.referrerHead}>
                <Link
                  to="/o/$org/projects/$project/e/$env"
                  params={{ org, project: r.project, env: r.environment }}
                  search={{ folder: r.folder, key: r.secret_id }}
                  className={styles.referrerLink}
                >
                  <CornerDownRight size={13} strokeWidth={2.2} aria-hidden />
                  {r.project}
                </Link>
                <EnvChip name={r.environment} color={colorOf(r.project, r.environment)} pill />
              </span>
              <span className={styles.referrerKey}>{r.key}</span>
            </div>
          ))}
          {referrers.length > SHOWN && !allReferrers && (
            <Button variant="link" className={styles.more} onClick={() => setAllReferrers(true)}>
              {tr('全部 {count} 处', { count: referrers.length })}
            </Button>
          )}
        </section>
      )}
      <section className={styles.section}>
        <h3 className={layout.sectionLabel}>{tr('版本||many')}</h3>
        {versions.slice(0, SHOWN).map((v, i) => (
          <div key={v.version} className={styles.versionRow}>
            <span className={clsx(styles.versionMain, i > 0 && styles.older)}>
              <span className={clsx(styles.vnum, i === 0 && styles.vcurrent)}>v{v.version}</span>
              <Stamp time={relativeTime(v.at)} by={v.by} />
            </span>
            {i === 0 ? (
              <span className={layout.muted}>{tr('当前')}</span>
            ) : (
              s.can.rollback &&
              v.op !== 'delete' && (
                <Button variant="link" disabled={staged} onClick={() => onRollback(v)}>
                  {tr('回滚到此版本')}
                </Button>
              )
            )}
          </div>
        ))}
        {versions.length > SHOWN && (
          <Button variant="link" className={styles.more} onClick={onHistory}>
            {tr('全部 {count} 个版本', { count: versions.length })}
          </Button>
        )}
      </section>
      {s.ref && s.can.write && !draft?.deleted && (
        <div className={styles.refActions}>
          <Button variant="secondary" onClick={onReplaceSource}>
            {tr('更换来源')}
          </Button>
          {!s.ref.broken && (
            <Button variant="secondary" onClick={onLocalize}>
              {tr('转为本地值')}
            </Button>
          )}
        </div>
      )}
      {s.can.delete && (
        <div className={styles.foot}>
          {draft?.deleted ? (
            <Button variant="secondary" size="lg" onClick={onUndoDelete}>
              {tr('撤销删除')}
            </Button>
          ) : (
            <Button variant="dangerText" size="lg" onClick={onDelete}>
              {tr('删除')}
            </Button>
          )}
        </div>
      )}
    </aside>
  );
}
