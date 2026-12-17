import { useMutation } from '@tanstack/react-query';
import clsx from 'clsx';
import { useEffect, useState } from 'react';
import { revealSecretMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { RevealInputBody, RevealOutputBody, Secret } from '@/api/gen/types.gen';
import { errorMessage } from '@/lib/errors';
import { bytes, EMPTY } from '@/lib/format';
import { Button, layout, useToast } from '@/ui';
import { Dots } from './bits';
import styles from './Inspector.module.css';

/** Shown values go back to dots after this long, and when the tab is hidden. */
const SHOW_FOR = 30_000;

type Purpose = RevealInputBody['purpose'];

export function saveFile(base64: string, name: string) {
  const bin = atob(base64);
  const data = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) data[i] = bin.charCodeAt(i);
  const url = URL.createObjectURL(new Blob([data]));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/**
 * Reads a value only when asked: show, copy or download. Every read is an
 * audited request; nothing is fetched to draw the page.
 */
export function useReveal(org: string, secretId: string, version?: number) {
  const toast = useToast();
  const reveal = useMutation(revealSecretMutation());
  const [shown, setShown] = useState<RevealOutputBody | null>(null);
  const [busy, setBusy] = useState<Purpose | null>(null);
  const [error, setError] = useState<string>();

  // biome-ignore lint/correctness/useExhaustiveDependencies: reset when another key or version is shown
  useEffect(() => {
    setShown(null);
    setError(undefined);
  }, [secretId, version]);

  useEffect(() => {
    if (!shown) return;
    const timer = setTimeout(() => setShown(null), SHOW_FOR);
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') setShown(null);
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [shown]);

  const read = async (purpose: Purpose) => {
    setError(undefined);
    setBusy(purpose);
    try {
      return await reveal.mutateAsync({ path: { org, secret: secretId }, body: { purpose, version } });
    } catch (err) {
      setError(errorMessage(err));
      return null;
    } finally {
      setBusy(null);
    }
  };

  return {
    shown,
    busy,
    error,
    show: async () => {
      const r = await read('show');
      if (r) setShown(r);
    },
    hide: () => setShown(null),
    copy: async () => {
      const r = await read('copy');
      if (!r) return;
      try {
        await navigator.clipboard.writeText(r.value ?? '');
        toast('已复制');
      } catch {
        setError('无法写入剪贴板');
      }
    },
    download: async () => {
      const r = await read('download');
      if (r?.file) saveFile(r.file, r.file_name ?? 'file');
    },
  };
}

/** The value box of the inspector: dots, with 显示 and 复制 (or 下载 for files). */
export function SecretValue({ org, secret }: { org: string; secret: Secret }) {
  const r = useReveal(org, secret.id);
  if (!secret.can.read) {
    return (
      <div className={styles.secret}>
        <span className={layout.muted}>无权查看</span>
      </div>
    );
  }
  const isFile = secret.value_type === 'file' && !secret.ref;
  const multiline = r.shown?.value_type === 'multiline';
  return (
    <div className={styles.secretWrap}>
      <div className={clsx(styles.secret, multiline && styles.secretOpen)}>
        {isFile ? (
          <span className={styles.secretFile}>
            <span className={styles.secretText}>{secret.file_name ?? EMPTY}</span>
            <span className={layout.muted}>{bytes(secret.size)}</span>
          </span>
        ) : r.shown ? (
          multiline ? (
            <pre className={styles.secretPre}>{r.shown.value}</pre>
          ) : (
            <span className={styles.secretText} title={r.shown.value ?? ''}>
              {r.shown.value_type === 'file' ? (r.shown.file_name ?? EMPTY) : r.shown.value || EMPTY}
            </span>
          )
        ) : (
          <Dots className={styles.secretText} />
        )}
        <span className={styles.secretActions}>
          {isFile ? (
            <Button size="sm" pending={r.busy === 'download'} onClick={() => void r.download()}>
              下载
            </Button>
          ) : (
            <>
              <Button
                size="sm"
                pending={r.busy === 'show'}
                onClick={() => (r.shown ? r.hide() : void r.show())}
              >
                {r.shown ? '隐藏' : '显示'}
              </Button>
              <Button size="sm" pending={r.busy === 'copy'} onClick={() => void r.copy()}>
                复制
              </Button>
            </>
          )}
        </span>
      </div>
      {r.error && <span className={layout.errorText}>{r.error}</span>}
    </div>
  );
}
