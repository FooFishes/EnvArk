import clsx from 'clsx';
import { Lock, Plus } from 'lucide-react';
import type { ButtonHTMLAttributes } from 'react';
import { tr } from '@/i18n';
import { CapText } from './CapText';
import styles from './EnvChip.module.css';

export type EnvColor = 'celadon' | 'mist' | 'gamboge' | 'clay' | 'graphite' | 'indigo';

export const envColors: { color: EnvColor; name: string }[] = [
  { color: 'celadon', name: tr('青瓷') },
  { color: 'mist', name: tr('雾蓝') },
  { color: 'gamboge', name: tr('藤黄') },
  { color: 'clay', name: tr('陶土') },
  { color: 'graphite', name: tr('墨灰') },
  { color: 'indigo', name: tr('黛蓝') },
];

/** Default color for common environment names. */
export function defaultEnvColor(name: string, index = 0): EnvColor {
  const known: Record<string, EnvColor> = {
    dev: 'celadon',
    test: 'clay',
    staging: 'gamboge',
    prod: 'indigo',
  };
  return known[name] ?? (['mist', 'graphite'] as const)[index % 2] ?? 'mist';
}

/** The CSS class that sets --env-bg and --env-fg for a color. */
export function envClass(color: string): string | undefined {
  return styles[color as EnvColor];
}

interface EnvChipProps {
  name: string;
  color: string;
  protectedEnv?: boolean;
  /** Pill shape, next to a path or key. */
  pill?: boolean;
  className?: string;
}

/** Marks an environment. The name is always written; color only helps. */
export function EnvChip({ name, color, protectedEnv, pill, className }: EnvChipProps) {
  return (
    <span className={clsx(styles.chip, pill && styles.pill, envClass(color), className)}>
      <CapText>{name}</CapText>
      {protectedEnv && <Lock size={11} strokeWidth={2.6} role="img" aria-label={tr('受保护')} />}
    </span>
  );
}

interface EnvRadioProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'color'> {
  name: string;
  color: string;
  checked: boolean;
}

/** One option of a single-choice environment picker; wrap in role="radiogroup". */
export function EnvRadio({ name, color, checked, className, ...rest }: EnvRadioProps) {
  return (
    // A styled chip; the group around it is role="radiogroup".
    // biome-ignore lint/a11y/useSemanticElements: chip-shaped radio needs a button
    <button
      type="button"
      role="radio"
      aria-checked={checked}
      className={clsx(styles.chip, styles.radio, envClass(color), className)}
      {...rest}
    >
      <CapText>{name}</CapText>
    </button>
  );
}

/** The 添加 placeholder for environments. */
export function EnvAddChip(props: ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button type="button" className={clsx(styles.chip, styles.add)} {...props}>
      <Plus size={12} strokeWidth={2.6} aria-hidden />
      <CapText>{props.children ?? tr('添加')}</CapText>
    </button>
  );
}
