import clsx from 'clsx';
import { FileText, Upload } from 'lucide-react';
import { type ReactNode, useRef } from 'react';
import { tr } from '@/i18n';
import { BlurText } from './BlurText';
import { Button } from './Button';
import styles from './DropZone.module.css';
import { useFileDrop } from './fileDrop';

interface DropZoneProps {
  /** The file chosen, if there is one. */
  file?: { name: string; note?: ReactNode } | null;
  accept?: string;
  onFile: (file: File) => void;
  /** Id of the file input, for a label elsewhere. */
  id?: string;
  /** Name of the file input, where no label is. */
  label?: string;
  describedBy?: string;
  /** What files it takes, while there is none. */
  hint?: ReactNode;
  /** One row instead of a wide field: for a file that is optional, or already chosen. */
  slim?: boolean;
  /** Further buttons before the one that chooses. */
  actions?: ReactNode;
}

/** Takes one file, chosen or dragged in. While a file is held over the window the zone opens up for it. */
export function DropZone({
  file,
  accept,
  onFile,
  id,
  label,
  describedBy,
  hint,
  slim,
  actions,
}: DropZoneProps) {
  const input = useRef<HTMLInputElement>(null);
  const zone = useRef<HTMLDivElement>(null);
  const drag = useFileDrop(zone, onFile);
  const invite =
    drag === 'over' ? tr('松开以上传') : drag ? tr('拖到这里上传') : slim && hint ? hint : tr('拖入文件，或');

  return (
    <div ref={zone} className={clsx(styles.zone, slim && styles.slim)} data-drag={drag ?? undefined}>
      {!slim && (
        <span className={styles.icon} aria-hidden>
          {file ? <FileText size={20} strokeWidth={1.8} /> : <Upload size={20} strokeWidth={1.8} />}
        </span>
      )}
      {file ? (
        <span key={file.name} className={styles.file}>
          <span className={styles.name}>{file.name}</span>
          {file.note}
        </span>
      ) : (
        <span className={styles.text}>
          {typeof invite === 'string' ? <BlurText>{invite}</BlurText> : invite}
        </span>
      )}
      {slim && <span className={styles.push} />}
      {actions}
      <Button
        size={slim ? 'sm' : undefined}
        variant="secondary"
        aria-describedby={describedBy}
        onClick={() => input.current?.click()}
      >
        <BlurText>{file ? tr('重新选择') : tr('选择文件')}</BlurText>
      </Button>
      {hint && !slim && <span className={styles.hint}>{hint}</span>}
      <input
        ref={input}
        id={id}
        type="file"
        hidden
        accept={accept}
        aria-label={label}
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = '';
          if (f) onFile(f);
        }}
      />
    </div>
  );
}
