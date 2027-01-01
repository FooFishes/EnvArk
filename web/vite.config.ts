import { fileURLToPath, URL } from 'node:url';
import { tanstackRouter } from '@tanstack/router-plugin/vite';
import react from '@vitejs/plugin-react';
import { defineConfig, loadEnv } from 'vite';

// `pnpm dev` answers every request with mock data (MSW).
// `pnpm dev:server` sends /api/ and the MCP endpoint to a running envark-server instead.
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  const serverURL = env.ENVARK_SERVER_URL ?? 'http://localhost:8080';
  return {
    plugins: [tanstackRouter({ target: 'react', autoCodeSplitting: true }), react()],
    resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
    define: {
      'import.meta.env.VITE_MOCK': JSON.stringify(mode !== 'server' && mode !== 'production'),
      // Shown next to the server's version when the two cannot work together.
      'import.meta.env.VITE_CONSOLE_VERSION': JSON.stringify(env.ENVARK_VERSION || 'dev'),
    },
    server: {
      port: 5173,
      proxy:
        mode === 'server'
          ? Object.fromEntries(
              ['/api/', '/mcp', '/oauth/', '/.well-known/oauth-'].map((path) => [
                path,
                { target: serverURL, changeOrigin: false },
              ]),
            )
          : undefined,
    },
    css: { modules: { localsConvention: 'camelCaseOnly' } },
    test: {
      environment: 'happy-dom',
      setupFiles: ['./src/test/setup.ts'],
      include: ['src/**/*.test.{ts,tsx}'],
    },
  };
});
