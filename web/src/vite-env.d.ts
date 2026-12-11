/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** True when `pnpm dev` answers the API with mock data. */
  readonly VITE_MOCK: boolean;
}
