import { FileText, Upload } from 'lucide-react';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { tr } from '@/i18n';
import { BlurText } from './BlurText';
import { Button } from './Button';
import styles from './DropZone.module.css';

interface DropZoneProps {
  /** The file chosen, if there is one. */
  file?: { name: string; note?: ReactNode } | null;
  accept?: string;
  onFile: (file: File) => void;
}

/**
 * Takes one file, chosen or dragged in. While a file is held over the window
 * the zone opens up for it, and a file let go beside the zone does not make
 * the browser leave the page.
 */
export function DropZone({ file, accept, onFile }: DropZoneProps) {
  const input = useRef<HTMLInputElement>(null);
  const zone = useRef<HTMLDivElement>(null);
  const take = useRef(onFile);
  take.current = onFile;
  // Near: a file is over the window. Over: it is over the zone.
  const [drag, setDrag] = useState<'near' | 'over' | null>(null);

  useEffect(() => {
    const holdsFile = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes('Files');
    const inZone = (e: DragEvent) => e.target instanceof Node && zone.current?.contains(e.target) === true;
    const over = (e: DragEvent) => {
      if (!holdsFile(e)) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = inZone(e) ? 'copy' : 'none';
      setDrag(inZone(e) ? 'over' : 'near');
    };
    const leave = (e: DragEvent) => {
      if (!e.relatedTarget) setDrag(null);
    };
    const drop = (e: DragEvent) => {
      if (!holdsFile(e)) return;
      e.preventDefault();
      setDrag(null);
      const f = e.dataTransfer?.files[0];
      if (f && inZone(e)) take.current(f);
    };
    window.addEventListener('dragover', over);
    window.addEventListener('dragleave', leave);
    window.addEventListener('drop', drop);
    return () => {
      window.removeEventListener('dragover', over);
      window.removeEventListener('dragleave', leave);
      window.removeEventListener('drop', drop);
    };
  }, []);

  return (
    <div ref={zone} className={styles.zone} data-drag={drag ?? undefined}>
      <span className={styles.icon} aria-hidden>
        {file ? <FileText size={20} strokeWidth={1.8} /> : <Upload size={20} strokeWidth={1.8} />}
      </span>
      {file ? (
        <span key={file.name} className={styles.file}>
          <span className={styles.name}>{file.name}</span>
          {file.note}
        </span>
      ) : (
        <span className={styles.text}>
          <BlurText>{drag ? tr('松开以上传') : tr('拖入文件，或')}</BlurText>
        </span>
      )}
      <Button variant="secondary" onClick={() => input.current?.click()}>
        <BlurText>{file ? tr('重新选择') : tr('选择文件')}</BlurText>
      </Button>
      <input
        ref={input}
        type="file"
        hidden
        accept={accept}
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = '';
          if (f) onFile(f);
        }}
      />
    </div>
  );
}
