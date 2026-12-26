import { Languages } from 'lucide-react';
import { chooseLocale, currentLocale, locales, tr } from '@/i18n';
import { Menu, MenuChoiceItem, MenuChoices, NativeSelect } from '@/ui';
import styles from './LanguageMenu.module.css';

/* Choosing another language loads the page again in it. */

/** The language as one line of the user menu. */
export function LanguageItem() {
  return (
    <MenuChoiceItem label={tr('语言')} value={currentLocale()} options={locales} onChange={chooseLocale} />
  );
}

/** The language on pages without a user menu, in the corner where the user menu is elsewhere. */
export function LanguageMenu() {
  const name = locales.find((l) => l.id === currentLocale())?.name ?? '';
  return (
    <Menu
      align="end"
      trigger={
        <button type="button" className={styles.trigger} aria-label={tr('语言：{name}', { name })}>
          <Languages size={16} strokeWidth={1.8} aria-hidden />
          {name}
        </button>
      }
    >
      <MenuChoices label={tr('语言')} value={currentLocale()} options={locales} onChange={chooseLocale} />
    </Menu>
  );
}

/** The language in 个人设置. */
export function LanguageSelect({ id }: { id?: string }) {
  return (
    <NativeSelect
      id={id}
      fit="md"
      value={currentLocale()}
      onChange={(e) => {
        const next = locales.find((l) => l.id === e.target.value);
        if (next) chooseLocale(next.id);
      }}
    >
      {locales.map((l) => (
        <option key={l.id} value={l.id} lang={l.id}>
          {l.name}
        </option>
      ))}
    </NativeSelect>
  );
}
