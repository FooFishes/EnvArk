import { defineConfig } from '@hey-api/openapi-ts';

// Generates request functions, types and TanStack Query options from the
// contract exported by the server (go generate ./api).
export default defineConfig({
  input: '../api/openapi.json',
  output: { path: 'src/api/gen' },
  plugins: [
    '@hey-api/client-fetch',
    '@hey-api/typescript',
    { name: '@hey-api/sdk', operations: { strategy: 'flat' } },
    '@tanstack/react-query',
  ],
});
