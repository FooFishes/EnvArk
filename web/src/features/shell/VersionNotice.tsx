import { useQuery } from '@tanstack/react-query';
import { TriangleAlert } from 'lucide-react';
import { getMetaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { CONSOLE_VERSION, isIncompatible } from '@/api/version';
import { tr } from '@/i18n';
import { Reveal } from '@/ui';
import styles from './VersionNotice.module.css';

/** Names both versions at the top of the page while the console and the server cannot work together. */
export function VersionNotice() {
  const { data: meta } = useQuery(getMetaOptions());
  return (
    <Reveal show={Boolean(meta && isIncompatible(meta))}>
      <div role="alert" className={styles.notice}>
        <TriangleAlert size={15} strokeWidth={2.2} aria-hidden />
        {tr('Web 控制台与服务端的版本不兼容：控制台 {console}，服务端 {version}', {
          console: CONSOLE_VERSION,
          version: meta?.version,
        })}
      </div>
    </Reveal>
  );
}
