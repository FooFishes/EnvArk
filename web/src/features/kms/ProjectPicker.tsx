import { ChevronDown } from 'lucide-react';
import { Button, Menu, MenuCheckboxItem, MenuSeparator } from '@/ui';
import styles from './Kms.module.css';

/** Which projects the list shows: some by name, or every project. */
export type Selection = { all: true } | { all: false; projects: string[] };

/**
 * A dropdown of checkboxes over the projects whose KMS keys the caller sees,
 * with 全选 on top. The last ticked project stays ticked.
 */
export function ProjectPicker({
  projects,
  value,
  onChange,
}: {
  projects: string[];
  value: Selection;
  onChange: (next: Selection) => void;
}) {
  const ticked = value.all ? projects : value.projects;
  const label = value.all
    ? `全部项目（${projects.length}）`
    : ticked.length === 1
      ? ticked[0]
      : `已选 ${ticked.length} 项`;
  const toggle = (name: string, on: boolean) => {
    const next = on ? [...ticked, name] : ticked.filter((p) => p !== name);
    if (next.length === 0) return;
    const ordered = projects.filter((p) => next.includes(p));
    onChange(ordered.length === projects.length ? { all: true } : { all: false, projects: ordered });
  };
  return (
    <Menu
      trigger={
        <Button aria-label={`项目：${label}`} className={styles.picker}>
          <span className={styles.pickerText}>{label}</span>
          <ChevronDown size={14} strokeWidth={2.2} aria-hidden />
        </Button>
      }
    >
      <MenuCheckboxItem checked={value.all} onCheckedChange={(on) => on && onChange({ all: true })}>
        全选
      </MenuCheckboxItem>
      <MenuSeparator />
      {projects.map((p) => (
        <MenuCheckboxItem key={p} mono checked={ticked.includes(p)} onCheckedChange={(on) => toggle(p, on)}>
          {p}
        </MenuCheckboxItem>
      ))}
    </Menu>
  );
}
