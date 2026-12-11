import { useState } from 'react';
import { t } from './i18n';
import { errorMessage, request } from './utils';

export function Diagnostics() {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [isError, setIsError] = useState(false);

  async function download() {
    setBusy(true);
    setMessage('');
    setIsError(false);
    try {
      const response = await request('/api/diagnostics', { signal: AbortSignal.timeout(15000) });
      const report: unknown = await response.json();
      const url = URL.createObjectURL(new Blob([JSON.stringify(report, null, 2)], { type: 'application/json' }));
      const link = document.createElement('a');
      link.href = url;
      link.download = 'cloud-torrent-diagnostics.json';
      document.body.append(link);
      link.click();
      link.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      setMessage(t('Diagnostics download started.'));
      setIsError(false);
    } catch (error) {
      setMessage(t`Unable to download diagnostics: ${errorMessage(error)}`);
      setIsError(true);
    } finally {
      setBusy(false);
    }
  }

  return <details className="settings-advanced" onToggle={event => {
    if (!event.currentTarget.open && (message || isError)) {
      setMessage('');
      setIsError(false);
    }
  }}>
    <summary>{t('Diagnostics')}</summary>
    <p className="muted">{t('Health and aggregate activity only; excludes filenames, links, credentials and server paths.')}</p>
    <button type="button" onClick={() => void download()} disabled={busy} aria-busy={busy}>
      {busy ? t('Preparing diagnostics…') : t('Download diagnostics')}
    </button>
    <p role="status" aria-live="polite" className={isError ? 'torrent-error' : undefined}>{message}</p>
  </details>;
}
