import { Tabs } from '@base-ui/react/tabs';
import clsx from 'clsx';
import { type CSSProperties, useMemo, useState } from 'react';
import type { Secret } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { Button, CancelButton, Dialog, DropZone, layout, Textarea } from '@/ui';
import { OpTag } from './bits';
import styles from './dialogs.module.css';
import { dotenvErrorText, parseDotenv } from './dotenv';
import { type ImportEntry, planImport, type Staged } from './staged';

interface ImportDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  env: string;
  /** Folder the keys go into. */
  folder: string;
  secrets: Secret[];
  staged: Staged;
  onImport: (entries: ImportEntry[]) => void;
}

/** Reads a pasted or uploaded .env file into changes that wait for 保存. */
export function ImportDialog({
  open,
  onOpenChange,
  env,
  folder,
  secrets,
  staged,
  onImport,
}: ImportDialogProps) {
  const [tab, setTab] = useState<'paste' | 'file'>('paste');
  const [text, setText] = useState('');
  const [file, setFile] = useState<{ name: string; text: string } | null>(null);

  const source = tab === 'paste' ? text : (file?.text ?? '');
  const parsed = useMemo(() => parseDotenv(source), [source]);
  const plan = useMemo(
    () => planImport(staged, secrets, folder, parsed.entries),
    [staged, secrets, folder, parsed.entries],
  );
  const n = parsed.entries.length;

  const close = (o: boolean) => {
    if (!o) {
      setText('');
      setFile(null);
      setTab('paste');
    }
    onOpenChange(o);
  };

  const pick = async (f: File) => setFile({ name: f.name, text: await f.text() });
  const creates = plan.filter((p) => p.op === 'create').length;
  const counts = [
    creates && tr('新增 {creates} 项', { creates }),
    n - creates && tr('修改 {n} 项', { n: n - creates }),
  ]
    .filter(Boolean)
    .join(tr('，'));

  return (
    <Dialog
      open={open}
      onOpenChange={close}
      title={tr('导入 .env 文件')}
      meta={<span>{`${env} ${folder}`}</span>}
      width={620}
      summary={n > 0 && counts}
      actions={
        <>
          <CancelButton onClick={() => close(false)} />
          <Button
            variant="primary"
            size="lg"
            disabled={n === 0}
            onClick={() => {
              onImport(parsed.entries.map((e) => ({ key: e.key, value: e.value })));
              close(false);
            }}
          >
            {tr('加入 {n} 项改动', { n })}
          </Button>
        </>
      }
    >
      <Tabs.Root value={tab} onValueChange={(v) => setTab(v as 'paste' | 'file')} className={styles.tabsRoot}>
        <Tabs.List className={styles.tabs}>
          <Tabs.Tab value="paste" className={styles.tab}>
            {tr('粘贴')}
          </Tabs.Tab>
          <Tabs.Tab value="file" className={styles.tab}>
            {tr('上传文件')}
          </Tabs.Tab>
          <Tabs.Indicator className={styles.tabIndicator} />
        </Tabs.List>
        <Tabs.Panel value="paste" className={styles.tabPanel}>
          <label htmlFor="env-import-text" className="sr-only">
            {tr('.env 内容')}
          </label>
          <Textarea
            id="env-import-text"
            mono
            rows={6}
            className={styles.envText}
            value={text}
            placeholder="KEY=VALUE"
            onChange={(e) => setText(e.target.value)}
          />
        </Tabs.Panel>
        <Tabs.Panel value="file" className={styles.tabPanel}>
          <DropZone
            file={file && { name: file.name }}
            accept=".env,text/plain,*"
            onFile={(f) => void pick(f)}
          />
        </Tabs.Panel>
      </Tabs.Root>
      {parsed.errors.length > 0 && (
        <ul className={styles.errors}>
          {parsed.errors.map((e) => (
            <li key={e.line} className={layout.errorText}>
              {dotenvErrorText(e)}
            </li>
          ))}
        </ul>
      )}
      {n > 0 && (
        <div className={styles.listBox}>
          <table className={clsx(layout.table, layout.dense)}>
            <colgroup>
              <col className={styles.cImportKey} />
              <col />
            </colgroup>
            <thead>
              <tr>
                <th scope="col">{tr('键名')}</th>
                <th scope="col">{tr('改动')}</th>
              </tr>
            </thead>
            <tbody>
              {plan.map((p, i) => (
                <tr key={p.key} className={styles.arrive} style={{ '--i': Math.min(i, 12) } as CSSProperties}>
                  <th scope="row" className={styles.pathCell}>
                    {p.key}
                  </th>
                  <td>
                    <OpTag op={p.op} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Dialog>
  );
}
