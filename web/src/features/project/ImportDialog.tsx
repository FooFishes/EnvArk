import { Tabs } from '@base-ui/react/tabs';
import clsx from 'clsx';
import { FileText, Upload } from 'lucide-react';
import { type ChangeEvent, useMemo, useRef, useState } from 'react';
import type { Secret } from '@/api/gen/types.gen';
import { Button, CancelButton, Dialog, layout, Textarea } from '@/ui';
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
  const input = useRef<HTMLInputElement>(null);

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

  const pick = async (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0];
    e.target.value = '';
    if (f) setFile({ name: f.name, text: await f.text() });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={close}
      title="导入 .env 文件"
      meta={<span>{`${env} ${folder}`}</span>}
      width={620}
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
            加入 {n} 项改动
          </Button>
        </>
      }
    >
      <Tabs.Root value={tab} onValueChange={(v) => setTab(v as 'paste' | 'file')} className={styles.tabsRoot}>
        <Tabs.List className={styles.tabs}>
          <Tabs.Tab value="paste" className={styles.tab}>
            粘贴
          </Tabs.Tab>
          <Tabs.Tab value="file" className={styles.tab}>
            上传文件
          </Tabs.Tab>
          <Tabs.Indicator className={styles.tabIndicator} />
        </Tabs.List>
        <Tabs.Panel value="paste" className={styles.tabPanel}>
          <label htmlFor="env-import-text" className="sr-only">
            .env 内容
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
          <div className={styles.upload}>
            {file && (
              <span className={styles.uploadName}>
                <FileText size={15} strokeWidth={2} aria-hidden />
                {file.name}
              </span>
            )}
            <Button
              variant="secondary"
              icon={<Upload size={14} strokeWidth={2.2} aria-hidden />}
              onClick={() => input.current?.click()}
            >
              {file ? '重新选择' : '选择文件'}
            </Button>
            <input ref={input} type="file" hidden accept=".env,text/plain,*" onChange={(e) => void pick(e)} />
          </div>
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
                <th scope="col">键名</th>
                <th scope="col">改动</th>
              </tr>
            </thead>
            <tbody>
              {plan.map((p) => (
                <tr key={p.key}>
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
