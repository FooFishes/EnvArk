/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** True when `pnpm dev` answers the API with mock data. */
  readonly VITE_MOCK: boolean;
  /** The console's release, from ENVARK_VERSION at build time; "dev" otherwise. */
  readonly VITE_CONSOLE_VERSION: string;
}
