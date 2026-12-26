import { Languages } from 'lucide-react';
import { chooseLocale, currentLocale, locales, tr } from '@/i18n';
import { Menu, MenuChoices } from '@/ui';
import styles from './LanguageMenu.module.css';

/** The languages of the console, for a menu. Choosing another one loads the page again in it. */
export function LanguageChoices() {
  return <MenuChoices label={tr('语言')} value={currentLocale()} options={locales} onChange={chooseLocale} />;
}

/** The language on pages without a user menu; the trigger names the current one. */
export function LanguageMenu() {
  const name = locales.find((l) => l.id === currentLocale())?.name ?? '';
  return (
    <Menu
      align="center"
      trigger={
        <button type="button" className={styles.trigger} aria-label={tr('语言：{name}', { name })}>
          <Languages size={15} strokeWidth={1.8} aria-hidden />
          {name}
        </button>
      }
    >
      <LanguageChoices />
    </Menu>
  );
}
