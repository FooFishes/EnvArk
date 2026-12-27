import { Tooltip as BaseTooltip } from '@base-ui/react/tooltip';
import type { ReactElement } from 'react';
import styles from './Tooltip.module.css';

/**
 * The name of an icon button, and its shortcut if it has one. After the first
 * one shows, moving along a row of buttons shows the next at once.
 */
export function Tooltip({ text, keys, children }: { text: string; keys?: string; children: ReactElement }) {
  return (
    <BaseTooltip.Root>
      <BaseTooltip.Trigger render={children} />
      <BaseTooltip.Portal>
        <BaseTooltip.Positioner sideOffset={7} collisionPadding={8} className={styles.positioner}>
          {/* The button already carries the name for assistive technology. */}
          <BaseTooltip.Popup className={styles.popup} aria-hidden>
            {text}
            {keys && <kbd className={styles.keys}>{keys}</kbd>}
          </BaseTooltip.Popup>
        </BaseTooltip.Positioner>
      </BaseTooltip.Portal>
    </BaseTooltip.Root>
  );
}

export const TooltipProvider = BaseTooltip.Provider;
