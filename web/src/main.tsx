import './styles/global.css';
import { loadLocale, preferredLocale } from './i18n';

// Texts are looked up while modules load, so the language comes first and the
// rest of the console after it.
async function main() {
  await loadLocale(preferredLocale());
  const { start } = await import('./app');
  await start();
}

void main();
