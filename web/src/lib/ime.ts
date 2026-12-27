import type { KeyboardEvent } from 'react';

/**
 * Whether a key belongs to an input method, such as the Enter that takes a
 * candidate word. Safari ends the composition before that keydown and marks
 * it only by the key code 229.
 */
export function isImeKey(e: KeyboardEvent): boolean {
  return e.nativeEvent.isComposing || e.keyCode === 229;
}
