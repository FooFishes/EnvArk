import type { MetaOutputBody } from './gen/types.gen';

/** The API version this console is built against; the server reports its own in /meta. */
export const API_VERSION = 1;

export const CONSOLE_VERSION = import.meta.env.VITE_CONSOLE_VERSION;

/** True once /meta has answered with an API version this console does not speak. */
export function isIncompatible(meta: MetaOutputBody | undefined): boolean {
  return meta !== undefined && meta.api_version !== API_VERSION;
}
