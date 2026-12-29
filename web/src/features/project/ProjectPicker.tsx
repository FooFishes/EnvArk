import { ChevronDown } from 'lucide-react';
import { tr } from '@/i18n';
import { Button, Menu, MenuCheckboxItem, MenuSeparator } from '@/ui';
import styles from './ProjectPicker.module.css';

/** Which projects the list shows: some by name, or every project. */
export type Selection = { all: true } | { all: false; projects: string[] };

/** The selection a list's search holds: absent means every project. */
export function selectionOf(projects: string[] | undefined): Selection {
  return projects?.length ? { all: false, projects } : { all: true };
}

/** The search param of a selection, for navigate({ search }). */
export function projectsParam(next: Selection): string[] | undefined {
  return next.all ? undefined : next.projects;
}

/** Reads ?projects= from a route's search: a list, or one name as typed in a link. */
export function parseProjects(value: unknown): string[] | undefined {
  const list = typeof value === 'string' ? [value] : Array.isArray(value) ? value : [];
  const names = list.filter((p): p is string => typeof p === 'string' && p !== '');
  return names.length ? names : undefined;
}

interface ProjectPickerProps {
  projects: string[];
  value: Selection;
  onChange: (next: Selection) => void;
}

/** What is chosen, in few words: 全部项目（6）, web-app, 已选 2 项. */
export function selectionLabel(projects: string[], value: Selection): string {
  if (value.all) return tr('全部项目（{count}）', { count: projects.length });
  if (value.projects.length === 1) return value.projects[0] ?? '';
  return tr('已选 {count} 项', { count: value.projects.length });
}

/** Menu items that tick projects, with 全选 on top. The last ticked project stays ticked. */
export function ProjectChoices({ projects, value, onChange }: ProjectPickerProps) {
  const ticked = value.all ? projects : value.projects;
  const toggle = (name: string, on: boolean) => {
    const next = on ? [...ticked, name] : ticked.filter((p) => p !== name);
    if (next.length === 0) return;
    const ordered = projects.filter((p) => next.includes(p));
    onChange(ordered.length === projects.length ? { all: true } : { all: false, projects: ordered });
  };
  return (
    <>
      <MenuCheckboxItem checked={value.all} onCheckedChange={(on) => on && onChange({ all: true })}>
        {tr('全选')}
      </MenuCheckboxItem>
      <MenuSeparator />
      {projects.map((p) => (
        <MenuCheckboxItem key={p} mono checked={ticked.includes(p)} onCheckedChange={(on) => toggle(p, on)}>
          {p}
        </MenuCheckboxItem>
      ))}
    </>
  );
}

/** A dropdown of the projects a list spans, such as the KMS keys. */
export function ProjectPicker(props: ProjectPickerProps) {
  const label = selectionLabel(props.projects, props.value);
  return (
    <Menu
      trigger={
        <Button aria-label={tr('项目：{label}', { label })} className={styles.picker}>
          <span className={styles.text}>{label}</span>
          <ChevronDown size={14} strokeWidth={2.2} aria-hidden />
        </Button>
      }
    >
      <ProjectChoices {...props} />
    </Menu>
  );
}
