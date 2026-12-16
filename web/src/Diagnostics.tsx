import { useState } from 'react';
import { t } from './i18n';
import { bytes, errorMessage, request } from './utils';

interface RouteMetric {
  method: string;
  route: string;
  count: number;
  errors4xx: number;
  errors5xx: number;
  p50Ms: number;
  p95Ms: number;
}

interface VitalMetric {
  samples: number;
  p50Ms: number;
  p95Ms: number;
}

interface ClientErrorItem {
  lastSeen: string;
  kind: string;
  view: string;
  route?: string;
  status?: number;
  message: string;
  count: number;
}

interface DiagnosticsSnapshot {
  version: string;
  runtime: string;
  goroutines: number;
  uptimeSeconds: number;
  memory?: {
    heapAllocBytes: number;
    heapInuseBytes: number;
    gcCycles: number;
  };
  http: {
    Total: number;
    Active: number;
    Failed: number;
    Panics: number;
    Slow?: number;
    routes?: RouteMetric[];
  };
  telemetry?: {
    totalEvents: number;
    totalErrors: number;
    vitals?: Record<string, VitalMetric>;
    recentErrors?: ClientErrorItem[];
  };
}

function formatUptime(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds || 0));
  const days = Math.floor(s / 86400);
  const hours = Math.floor((s % 86400) / 3600);
  const mins = Math.floor((s % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m ${s % 60}s`;
}

export function Diagnostics() {
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(false);
  const [message, setMessage] = useState('');
  const [isError, setIsError] = useState(false);
  const [snapshot, setSnapshot] = useState<DiagnosticsSnapshot | null>(null);

  async function refreshSnapshot(manual = false) {
    setLoading(true);
    try {
      const response = await request('/api/diagnostics', { signal: AbortSignal.timeout(10000) });
      const report = await response.json() as DiagnosticsSnapshot;
      setSnapshot(report);
      if (manual && isError) {
        setMessage('');
        setIsError(false);
      }
    } catch (error) {
      if (manual) {
        setMessage(t`Unable to load live telemetry: ${errorMessage(error)}`);
        setIsError(true);
      }
    } finally {
      setLoading(false);
    }
  }

  async function download() {
    setBusy(true);
    setMessage('');
    setIsError(false);
    try {
      const response = await request('/api/diagnostics', { signal: AbortSignal.timeout(15000) });
      const report = await response.json() as DiagnosticsSnapshot;
      setSnapshot(report);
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

  const routes = snapshot?.http?.routes?.slice(0, 8) || [];
  const vitals = snapshot?.telemetry?.vitals || {};
  const recentErrors = snapshot?.telemetry?.recentErrors?.slice(0, 6) || [];
  const errorRate = snapshot && snapshot.http.Total > 0
    ? `${((snapshot.http.Failed / snapshot.http.Total) * 100).toFixed(2)}%`
    : '0.00%';

  return <details className="settings-advanced" onToggle={event => {
    if (event.currentTarget.open) {
      void refreshSnapshot();
    } else if (message || isError) {
      setMessage('');
      setIsError(false);
    }
  }}>
    <summary>{t('Diagnostics')}</summary>
    <p className="muted">{t('Health and aggregate activity only; excludes filenames, links, credentials and server paths.')}</p>
    <div className="obs-actions">
      <button type="button" className="small secondary" onClick={() => void refreshSnapshot(true)} disabled={loading} aria-busy={loading}>
        {loading ? t('Refreshing…') : t('Refresh')}
      </button>
      <button type="button" className="small" onClick={() => void download()} disabled={busy} aria-busy={busy}>
        {busy ? t('Preparing diagnostics…') : t('Download diagnostics')}
      </button>
      <a className="button small secondary" href="/metrics" target="_blank" rel="noopener noreferrer">
        {t('Prometheus metrics')}
      </a>
    </div>
    {snapshot && (
      <div className="obs-panel">
        <div className="obs-kpi-grid">
          <div className="obs-kpi"><span>{t('Uptime')}</span><strong>{formatUptime(snapshot.uptimeSeconds)}</strong></div>
          <div className="obs-kpi"><span>{t('Requests')}</span><strong>{snapshot.http.Total}</strong></div>
          <div className="obs-kpi"><span>{t('Error rate')}</span><strong>{errorRate}</strong></div>
          <div className="obs-kpi"><span>{t('Slow requests')}</span><strong>{snapshot.http.Slow ?? 0}</strong></div>
          <div className="obs-kpi"><span>{t('Memory')}</span><strong>{snapshot.memory ? bytes(snapshot.memory.heapAllocBytes) : '—'}</strong></div>
          <div className="obs-kpi"><span>{t('Goroutines')}</span><strong>{snapshot.goroutines}</strong></div>
          <div className="obs-kpi"><span>{t('Client errors')}</span><strong>{snapshot.telemetry?.totalErrors ?? 0}</strong></div>
          <div className="obs-kpi">
            <span>{t('Web Vitals')}</span>
            <strong>{vitals.fcp ? `FCP ${Math.round(vitals.fcp.p95Ms)}ms` : vitals.ttfb ? `TTFB ${Math.round(vitals.ttfb.p95Ms)}ms` : '—'}</strong>
          </div>
        </div>
        {routes.length > 0 && (
          <div className="obs-section">
            <h4>{t('Top API routes')}</h4>
            <div className="obs-table-wrap">
              <table className="obs-table">
                <thead>
                  <tr>
                    <th>{t('Route')}</th>
                    <th>{t('Calls')}</th>
                    <th>4xx / 5xx</th>
                    <th>p50</th>
                    <th>p95</th>
                  </tr>
                </thead>
                <tbody>
                  {routes.map(row => (
                    <tr key={`${row.method}:${row.route}`}>
                      <td><code>{row.method} {row.route}</code></td>
                      <td>{row.count}</td>
                      <td>{row.errors4xx} / {row.errors5xx}</td>
                      <td>{row.p50Ms}ms</td>
                      <td>{row.p95Ms}ms</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}
        <div className="obs-section">
          <h4>{t('Recent client errors')}</h4>
          {recentErrors.length === 0 ? (
            <p className="muted">{t('No client errors recorded.')}</p>
          ) : (
            <ul className="obs-error-list">
              {recentErrors.map((item, idx) => (
                <li key={`${item.kind}-${item.view}-${idx}`} className="obs-error-item">
                  <span className="badge">{item.kind} ×{item.count}</span>
                  <span className="muted">[{item.view}]</span>
                  <span className="obs-error-msg">{item.message}</span>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    )}
    <p role="status" aria-live="polite" className={isError ? 'torrent-error' : undefined}>{message}</p>
  </details>;
}
