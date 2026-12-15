import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { AppShell } from './AppShell';
import { renderInto, requiredElement } from './render';
import { t } from './i18n';
import { initializeTheme } from './theme';
import { initTelemetry } from './telemetry';
import '@fontsource-variable/noto-sans-sc';
import './app.css';

initializeTheme();
initTelemetry();
const container = document.getElementById('root');
if (!container) throw new Error('Application root is missing.');
flushSync(() => createRoot(container).render(<AppShell />));

// Each controller owns an independent React render surface inside the stable shell.
// Load only after the shell exists; Video.js keeps exclusive ownership of its host.
void import('./app').catch(error => {
  console.error('Application initialization failed:', error);
  renderInto(requiredElement('startup-error'), <p className="notice error" role="alert">
    {t`Application initialization failed: ${error instanceof Error ? error.message : String(error)}`}
  </p>);
});
