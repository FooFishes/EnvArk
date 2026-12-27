import { ChevronDown } from 'lucide-react';
import { tr } from '@/i18n';
import { Menu, MenuItem, MenuSeparator } from '@/ui';
import s from './shared.module.css';

const ALL = tr('全部文件夹');

/** Picks one folder to show, or all of them. */
export function FolderSelect({
  folders,
  value,
  onChange,
}: {
  folders: string[];
  value: string | undefined;
  onChange: (folder: string | undefined) => void;
}) {
  return (
    <Menu
      trigger={
        <button type="button" className={s.select}>
          <span className="sr-only">{tr('文件夹||one')}</span>
          {value ?? ALL}
          <ChevronDown size={12} strokeWidth={2.4} className={`${s.selectIcon} popup-chevron`} aria-hidden />
        </button>
      }
    >
      <MenuItem current={!value} onClick={() => onChange(undefined)}>
        {ALL}
      </MenuItem>
      {folders.length > 0 && <MenuSeparator />}
      {folders.map((f) => (
        <MenuItem key={f} mono current={f === value} onClick={() => onChange(f)}>
          {f}
        </MenuItem>
      ))}
    </Menu>
  );
}
