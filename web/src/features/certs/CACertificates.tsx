import { useQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { ShieldCheck } from 'lucide-react';
import { listCaCertificatesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { getCaCertificate } from '@/api/gen/sdk.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, EmptyState, ListSkeleton, layout, useToast } from '@/ui';
import styles from './Certs.module.css';
import { CertsTabs } from './CertsTabs';
import { caKindLabels } from './labels';

/** Saves text as a file through a temporary link. */
function save(text: string, fileName: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'application/x-x509-ca-cert' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = fileName;
  a.click();
  URL.revokeObjectURL(url);
}

/** Downloads the certificate of a CA, or its chain up to the root; failures show as a toast. */
export function useCADownload(org: string) {
  const toast = useToast();
  return async (ca: string, chain: boolean) => {
    try {
      const { data } = await getCaCertificate({ path: { org, ca }, query: { chain }, throwOnError: true });
      save(data.pem, data.file_name);
    } catch (err) {
      toast(errorMessage(err));
    }
  };
}

/**
 * 证书 / 私有 CA for members without view on the CAs: the CA certificates
 * every member may download, to install on their own devices.
 */
export function CACertificates({ org }: { org: string }) {
  const { data, isPending } = useQuery(listCaCertificatesOptions({ path: { org } }));
  const download = useCADownload(org);
  const cas = data?.cas ?? [];
  const list = useList(cas, (c) => [c.name]);

  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tr('私有 CA')} data-surface>
      <div className={styles.frameHead}>
        <CertsTabs org={org} current="ca" />
        <span className={layout.spacer} />
        {cas.length > 0 && (
          <ListSearch inline label={tr('搜索 CA')} value={list.q} onChange={list.setQuery} />
        )}
      </div>
      {isPending ? (
        <ListSkeleton />
      ) : cas.length === 0 ? (
        <EmptyState
          icon={<ShieldCheck size={22} strokeWidth={1.6} />}
          title={tr('暂无 CA')}
          text={tr('CA 证书安装到设备上后，设备信任该 CA 签发的内部服务证书')}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                <th scope="col" className={styles.w30}>
                  {tr('名称')}
                </th>
                <th scope="col" className={styles.w24}>
                  {tr('类型')}
                </th>
                <th scope="col">
                  <span className="sr-only">{tr('操作')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.rows.map((c) => (
                <tr key={c.name}>
                  <th scope="row" className={styles.name}>
                    {c.name}
                  </th>
                  <td>{caKindLabels[c.kind]}</td>
                  <td className={styles.rowActions}>
                    <Button
                      size="sm"
                      aria-label={tr('下载 {name} 的证书', { name: c.name })}
                      onClick={() => void download(c.name, false)}
                    >
                      {tr('下载证书')}
                    </Button>
                    {c.kind === 'intermediate' && (
                      <Button
                        size="sm"
                        aria-label={tr('下载 {name} 的证书链', { name: c.name })}
                        onClick={() => void download(c.name, true)}
                      >
                        {tr('下载证书链')}
                      </Button>
                    )}
                  </td>
                </tr>
              ))}
              {list.matched.length === 0 && (
                <tr>
                  <td colSpan={3} className={layout.muted}>
                    {tr('没有匹配的 CA')}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
          <ListPager page={list.current} pages={list.pages} onPage={list.setPage} />
        </div>
      )}
    </section>
  );
}
