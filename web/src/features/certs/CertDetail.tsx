import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { format } from 'date-fns';
import { type ReactNode, useId, useState } from 'react';
import {
  deleteCertificateMutation,
  getCertificateOptions,
  getCertificateQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { CertDetailOutputBody, CertInfo, CertReminder } from '@/api/gen/types.gen';
import { bytes, EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, layout, Tag, useToast } from '@/ui';
import { invalidateCerts } from './access';
import { shortDate } from './CertList';
import styles from './Certs.module.css';
import { DownloadDialog } from './DownloadDialog';
import { ExpiryMark } from './ExpiryMark';
import { certFormError } from './errors';
import {
  categoryLabels,
  channelLabels,
  extensionLabel,
  extKeyUsageLabel,
  keyUsageLabel,
  sourceFormatLabels,
} from './labels';
import { NewVersionDialog } from './NewVersionDialog';

const monthDay = (iso: string) => format(new Date(iso), 'M 月 d 日');

/** What a certificate of the chain is to the one uploaded. */
const chainRole = (x: CertInfo, i: number) => (i === 0 ? '本证书' : x.self_signed ? '根证书' : '中间证书');

/** The page of one hosted certificate: what was parsed, its versions, chain, key and reminders. */
export function CertDetail({ org, project, name }: { org: string; project: string; name: string }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const toast = useToast();
  const { data } = useSuspenseQuery(getCertificateOptions({ path: { org, project, cert: name } }));
  const [download, setDownload] = useState<{ version?: number } | null>(null);
  const [uploading, setUploading] = useState(false);
  const [deleting, setDeleting] = useState(false);
  // Which certificate of the chain the parsed items show: the uploaded one first.
  const [shownIndex, setShownIndex] = useState(0);
  const remove = useMutation({
    ...deleteCertificateMutation(),
    onSuccess: async () => {
      qc.removeQueries({ queryKey: getCertificateQueryKey({ path: { org, project, cert: name } }) });
      await invalidateCerts(qc, org);
      toast(`已删除证书 ${name}`);
      void navigate({ to: '/o/$org/certs', params: { org } });
    },
  });

  const c = data.certificate;
  const d = data.details;
  const leaf = d.certificates[0];
  const shown = d.certificates[shownIndex] ?? leaf;
  const shownAt = shown === leaf ? 0 : shownIndex;
  // Without the private key right, a key-only upload has nothing to download.
  const canDownload = c.can.private_key || c.status !== 'none';

  return (
    <div className={styles.page}>
      <section className={clsx(layout.island, styles.main)} aria-label={name} data-surface>
        {leaf && !d.chain_complete && (
          <div className={styles.banner}>
            <strong>证书链不完整</strong>
            {d.missing_issuer && <span>缺少中间证书 {d.missing_issuer.text}</span>}
          </div>
        )}
        <div className={styles.head}>
          <h1 className={styles.title}>{name}</h1>
          <Tag variant="outline">{categoryLabels[c.category]}</Tag>
          <ExpiryMark status={c.status} daysLeft={c.days_left} />
          {!c.can.manage && <Tag variant="weak">只读</Tag>}
          <span className={layout.spacer} />
          {canDownload && (
            <Button variant="secondary" onClick={() => setDownload({})}>
              下载
            </Button>
          )}
          {c.can.manage && (
            <>
              <Button variant="secondary" onClick={() => setUploading(true)}>
                上传新版本
              </Button>
              <Button variant="dangerText" onClick={() => setDeleting(true)}>
                删除
              </Button>
            </>
          )}
        </div>

        <Section
          title={shown && shownAt > 0 ? `解析项（${chainRole(shown, shownAt)} ${shownAt + 1}）` : '解析项'}
        >
          {shown ? (
            <CertItems cert={shown} alias={shownAt === 0 ? d.alias : undefined} />
          ) : (
            <dl className={styles.dl}>
              <dt>内容</dt>
              <dd>私钥，没有证书</dd>
              <dt>密钥算法</dt>
              <dd>{d.private_key?.algorithm ?? EMPTY}</dd>
              <dt>到期时间</dt>
              <dd className={styles.none}>{EMPTY}</dd>
            </dl>
          )}
        </Section>

        {shown && shown.extensions.length > 0 && (
          <Section title="其他扩展">
            <dl className={styles.dl}>
              {shown.extensions.map((x) => (
                <Extension key={x.oid} ext={x} />
              ))}
            </dl>
          </Section>
        )}

        <Section title="版本">
          <div className={styles.scroll}>
            <table className={clsx(layout.table, layout.dense)}>
              <thead>
                <tr>
                  <th scope="col">版本</th>
                  <th scope="col">上传</th>
                  <th scope="col">有效期</th>
                  <th scope="col">到期标记</th>
                  <th scope="col" className={styles.none}>
                    <span className="sr-only">操作</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {data.versions.map((v) => (
                  <tr key={v.version}>
                    <th scope="row" className={styles.mono}>
                      v{v.version}
                    </th>
                    <td>
                      {shortDate(v.uploaded_at)} <span className={styles.caption}>{v.uploaded_by}</span>
                    </td>
                    <td className={v.not_after ? undefined : styles.none}>
                      {v.not_before && v.not_after
                        ? `${shortDate(v.not_before)} 至 ${shortDate(v.not_after)}`
                        : EMPTY}
                    </td>
                    <td>
                      <ExpiryMark status={v.status} daysLeft={v.days_left} />
                    </td>
                    <td>
                      {v.version === c.version ? (
                        <Tag variant="weak">当前</Tag>
                      ) : (
                        canDownload && (
                          <Button
                            size="sm"
                            aria-label={`下载 v${v.version}`}
                            onClick={() => setDownload({ version: v.version })}
                          >
                            下载
                          </Button>
                        )
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Section>
      </section>

      <aside className={clsx(layout.island, styles.aside)} aria-label="证书概况">
        {leaf && (
          <Section title="证书链">
            <ol className={styles.chain}>
              {d.certificates.slice(0, d.chain_length).map((x, i) => (
                <li key={x.sha256}>
                  {/* Opens the parsed items of this certificate in the main column. */}
                  <button
                    type="button"
                    className={clsx(styles.chainCard, styles.chainButton)}
                    aria-pressed={i === shownAt}
                    aria-label={`查看第 ${i + 1} 张的解析项：${x.subject.text}`}
                    onClick={() => setShownIndex(i)}
                  >
                    <span className={styles.chainIndex}>{i + 1}</span>
                    <span className={styles.chainText}>
                      <span className={styles.mono}>{x.subject.text}</span>
                      <span className={styles.caption}>{chainRole(x, i)}</span>
                    </span>
                  </button>
                </li>
              ))}
              {!d.chain_complete && d.missing_issuer && (
                <li className={clsx(styles.chainCard, styles.chainMissing)}>
                  <span className={styles.chainIndex}>{d.chain_length + 1}</span>
                  <span className={styles.chainText}>
                    <span className={styles.mono}>{d.missing_issuer.text}</span>
                    <span className={styles.tags}>
                      <Tag variant="outline">缺失</Tag>
                      <span className={styles.caption}>中间证书</span>
                    </span>
                  </span>
                </li>
              )}
            </ol>
            {d.chain_complete && (
              <span className={styles.chainStatus}>
                <Tag variant="weak">证书链完整</Tag>
              </span>
            )}
          </Section>
        )}

        <Section title="私钥">
          <dl className={styles.dl}>
            <dt>内容</dt>
            <dd>{c.has_private_key ? '已保存，不显示' : '未上传'}</dd>
            {c.has_private_key && (
              <>
                <dt>下载</dt>
                <dd>{c.can.private_key ? '随证书一起下载' : '只有「下载私钥」权限可以下载'}</dd>
              </>
            )}
          </dl>
        </Section>

        {data.reminders.length > 0 && (
          <Section title="到期提醒">
            <ul className={styles.rows}>
              {data.reminders.map((r) => (
                <ReminderRow key={r.days} reminder={r} />
              ))}
            </ul>
          </Section>
        )}

        <Section title="文件">
          <dl className={styles.dl}>
            <dt>原始格式</dt>
            <dd>{sourceFormatLabels[data.current.source_format]}</dd>
            <dt>文件名</dt>
            <dd className={styles.mono}>{data.current.file_name}</dd>
            <dt>大小</dt>
            <dd>{bytes(data.current.size)}</dd>
          </dl>
        </Section>
      </aside>

      {download && (
        <DownloadDialog
          org={org}
          cert={data}
          version={download.version}
          open
          onOpenChange={(o) => !o && setDownload(null)}
        />
      )}
      {c.can.manage && (
        <>
          <NewVersionDialog org={org} cert={data} open={uploading} onOpenChange={setUploading} />
          <ConfirmDialog
            open={deleting}
            onOpenChange={(o) => {
              setDeleting(o);
              if (!o) remove.reset();
            }}
            title={`删除证书 ${name}？`}
            description={deleteText(data)}
            confirmLabel="删除证书"
            danger
            pending={remove.isPending}
            error={certFormError(remove.error, [])}
            onConfirm={() => remove.mutate({ path: { org, project, cert: name } })}
          />
        </>
      )}
    </div>
  );
}

function deleteText(data: CertDetailOutputBody): string {
  const n = data.versions.length;
  const key = data.versions.some((v) => v.has_private_key) ? '与保存的私钥' : '';
  return `将同时删除 ${n} 个版本${key}，删除后不可恢复。`;
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section className={styles.section} aria-labelledby={id}>
      <h2 id={id} className={layout.sectionLabel}>
        {title}
      </h2>
      {children}
    </section>
  );
}

function List({ items, mono }: { items: string[]; mono?: boolean }) {
  if (!items.length) return <span className={styles.none}>{EMPTY}</span>;
  return <span className={clsx(mono && styles.mono)}>{items.join('、')}</span>;
}

/** The 解析项 of the leaf certificate. */
export function CertItems({ cert: x, alias }: { cert: CertInfo; alias?: string }) {
  const san = [
    ...x.san.dns.map((v) => `DNS ${v}`),
    ...x.san.ip.map((v) => `IP ${v}`),
    ...x.san.email.map((v) => `邮箱 ${v}`),
    ...x.san.uri.map((v) => `URI ${v}`),
  ];
  const bc = x.basic_constraints;
  return (
    <dl className={styles.dl}>
      <dt>主题</dt>
      <dd className={styles.mono}>{x.subject.text || EMPTY}</dd>
      <dt>签发者</dt>
      <dd className={styles.mono}>{x.issuer.text || EMPTY}</dd>
      <dt>序列号</dt>
      <dd className={styles.mono}>{x.serial}</dd>
      <dt>有效期</dt>
      <dd>
        {shortDate(x.not_before)} 至 {shortDate(x.not_after)}
      </dd>
      <dt>SAN</dt>
      <dd>
        {san.length ? san.map((s) => <Tag key={s}>{s}</Tag>) : <span className={styles.none}>{EMPTY}</span>}
      </dd>
      <dt>公钥</dt>
      <dd>{x.public_key}</dd>
      <dt>签名算法</dt>
      <dd>{x.signature_algorithm}</dd>
      <dt>密钥用途</dt>
      <dd>
        <List items={x.key_usage.map(keyUsageLabel)} />
      </dd>
      <dt>扩展密钥用途</dt>
      <dd>
        <List items={x.ext_key_usage.map(extKeyUsageLabel)} />
      </dd>
      <dt>基本约束</dt>
      <dd>
        {bc.present ? `${bc.is_ca ? '是 CA' : '不是 CA'}；路径长度限制 ${bc.max_path_len ?? EMPTY}` : EMPTY}
      </dd>
      <dt>SHA-1 指纹</dt>
      <dd className={styles.mono}>{x.sha1}</dd>
      <dt>SHA-256 指纹</dt>
      <dd className={styles.mono}>{x.sha256}</dd>
      <dt>OCSP</dt>
      <dd>
        <List items={x.ocsp} mono />
      </dd>
      <dt>CRL</dt>
      <dd>
        <List items={x.crl} mono />
      </dd>
      {alias && (
        <>
          <dt>JKS 别名</dt>
          <dd className={styles.mono}>{alias}</dd>
        </>
      )}
    </dl>
  );
}

export function Extension({ ext: x }: { ext: CertInfo['extensions'][number] }) {
  const label = extensionLabel(x.name);
  const value = label
    ? x.count !== undefined
      ? `${label}（${x.count} 条）`
      : x.items?.length
        ? `${label} ${x.items.join('、')}`
        : label
    : x.items?.length
      ? x.items.join('、')
      : x.value;
  return (
    <>
      <dt className={styles.mono}>{x.oid}</dt>
      <dd className={styles.ext}>
        <span className={label ? undefined : styles.mono}>{value}</span>
        {x.critical && <span className={styles.caption}>关键扩展</span>}
      </dd>
    </>
  );
}

function ReminderRow({ reminder: r }: { reminder: CertReminder }) {
  let state: ReactNode;
  switch (r.state) {
    case 'sent':
      state = <span>已发送 {r.sent_at ? monthDay(r.sent_at) : ''}</span>;
      break;
    case 'pending':
      state = <span>即将发送</span>;
      break;
    case 'skipped':
      state = <span className={styles.none}>已跳过</span>;
      break;
    default:
      state = <span className={styles.none}>{monthDay(r.due_at)}</span>;
  }
  return (
    <li>
      <span className={styles.rowsLabel}>距到期 {r.days} 天</span>
      {state}
      {r.deliveries.length > 0 && (
        <span className={styles.tags}>
          {r.deliveries.map((d) => (
            <Tag key={d.channel} variant={d.failed ? 'danger' : d.pending ? 'weak' : 'default'}>
              {channelLabels[d.channel]}
              {d.failed ? ` ${d.failed} 个失败` : d.pending ? ' 发送中' : ''}
            </Tag>
          ))}
        </span>
      )}
    </li>
  );
}
