import { useCallback, useEffect, useState } from 'react';
import { t } from './i18n.js';
import { bytes, errorMessage, request } from './utils.js';

type DrawerMode = 'none' | 'batch-list' | 'batch-import' | 'history';

export function DownloadsWorkbench({ onImported }: { onImported?: () => void }) {
  const [mode, setMode] = useState<DrawerMode>('none');
  const [stagedCount, setStagedCount] = useState<number>(0);

  // Batch Import state
  const [batchPreview, setBatchPreview] = useState<{
    ready: { itemId: string; title: string; target: string; size: number; token: string }[];
    skipped: { itemId: string; fileName: string; reason: string }[];
  } | null>(null);
  const [batchFetchSubs, setBatchFetchSubs] = useState(true);
  const [batchBusy, setBatchBusy] = useState(false);
  const [batchMsg, setBatchMsg] = useState('');

  // Batch Film List state
  const [filmListText, setFilmListText] = useState('');
  const [filmQuality, setFilmQuality] = useState('1080p');
  const [filmCodec, setFilmCodec] = useState('x265');
  const [filmMaxGiB, setFilmMaxGiB] = useState('3');
  const [filmPreferYts, setFilmPreferYts] = useState(true);
  const [filmResults, setFilmResults] = useState<{
    title: string; year: number; owned: boolean;
    match?: { name: string; magnet: string; size: number; seeders: number; provider: string; isYts: boolean };
  }[]>([]);
  const [filmSelected, setFilmSelected] = useState<Set<number>>(new Set());
  const [filmBusy, setFilmBusy] = useState(false);
  const [filmMsg, setFilmMsg] = useState('');

  // Transfer History state
  const [history, setHistory] = useState<{ id: string; name: string; size: number; outcome: string; detail?: string; finishedAt: number }[]>([]);
  const [historyFilter, setHistoryFilter] = useState('');

  const refreshStagedCount = useCallback(async () => {
    try {
      const res = await request('/api/media-library/batch-import/preview');
      const data = await res.json() as { ready?: unknown[] };
      setStagedCount(Array.isArray(data.ready) ? data.ready.length : 0);
    } catch { /* optional */ }
  }, []);

  useEffect(() => {
    void refreshStagedCount();
  }, [refreshStagedCount]);

  const openBatchImport = async () => {
    if (mode === 'batch-import') { setMode('none'); return; }
    setMode('batch-import');
    setBatchBusy(true); setBatchMsg('');
    try {
      const res = await request('/api/media-library/batch-import/preview');
      const data = await res.json() as typeof batchPreview;
      setBatchPreview(data);
      setStagedCount(data?.ready?.length ?? 0);
    } catch (err) { setBatchMsg(errorMessage(err)); }
    finally { setBatchBusy(false); }
  };

  const confirmBatchImport = async () => {
    if (!batchPreview || batchPreview.ready.length === 0) return;
    setBatchBusy(true); setBatchMsg('');
    try {
      const res = await request('/api/media-library/batch-import/confirm', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          items: batchPreview.ready.map(r => ({ itemId: r.itemId, token: r.token })),
          fetchSubtitles: batchFetchSubs,
        }),
      });
      const data = await res.json() as { imported: string[] };
      setBatchMsg(t`Batch import queued ${data.imported.length} item(s).`);
      setBatchPreview(null);
      setStagedCount(0);
      onImported?.();
    } catch (err) { setBatchMsg(errorMessage(err)); }
    finally { setBatchBusy(false); }
  };

  const searchFilmList = async () => {
    if (!filmListText.trim()) return;
    setFilmBusy(true); setFilmMsg('');
    try {
      const res = await request('/api/batch-list/search', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          text: filmListText,
          rules: {
            quality: filmQuality,
            codec: filmCodec,
            maxSizeGiB: Number(filmMaxGiB) || 3.0,
            preferYts: filmPreferYts,
            excludeForeignDubs: true,
          },
        }),
      });
      const data = await res.json() as { results: typeof filmResults };
      const rows = data.results || [];
      setFilmResults(rows);
      const sel = new Set<number>();
      rows.forEach((r, idx) => { if (!r.owned && r.match) sel.add(idx); });
      setFilmSelected(sel);
      setFilmMsg(t`Matched ${sel.size} of ${rows.length} film(s).`);
    } catch (err) { setFilmMsg(errorMessage(err)); }
    finally { setFilmBusy(false); }
  };

  const enqueueFilmList = async () => {
    const items = [...filmSelected].map(idx => filmResults[idx]?.match).filter(Boolean).map(m => ({ magnet: m!.magnet, size: m!.size }));
    if (items.length === 0) return;
    setFilmBusy(true); setFilmMsg('');
    try {
      const res = await request('/api/batch-list/enqueue', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ items }),
      });
      const data = await res.json() as { queued: number; deferred: number };
      setFilmMsg(t`Queued ${data.queued} film(s), deferred ${data.deferred} due to disk cap.`);
      onImported?.();
    } catch (err) { setFilmMsg(errorMessage(err)); }
    finally { setFilmBusy(false); }
  };

  const loadHistory = async (outcome = historyFilter) => {
    try {
      const q = outcome ? `?outcome=${encodeURIComponent(outcome)}` : '';
      const res = await request(`/api/transfer-history${q}`);
      const data = await res.json() as { items: typeof history };
      setHistory(data.items || []);
    } catch { /* ignore */ }
  };

  const openDrawer = (next: DrawerMode) => {
    if (next === 'none' || mode === next) { setMode('none'); return; }
    if (next === 'batch-import') { void openBatchImport(); return; }
    setMode(next);
    if (next === 'history') void loadHistory();
  };

  useEffect(() => {
    if (mode === 'none') return;
    const onKey = (ev: KeyboardEvent) => { if (ev.key === 'Escape') setMode('none'); };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [mode]);

  return <div className="downloads-workbench">
    <div className="downloads-workbench-bar" role="toolbar" aria-label={t('Download tools')}>
      <span className="downloads-workbench-label">{t('Batch tools')}</span>
      <button type="button" className={`small ${mode === 'batch-list' ? 'primary' : 'secondary'}`}
        onClick={() => openDrawer('batch-list')}>
        {t('Batch film list')}
      </button>
      <button type="button" className={`small ${mode === 'batch-import' ? 'primary' : 'secondary'}`}
        onClick={() => openDrawer('batch-import')}>
        {t('Batch import ready')}{stagedCount > 0 ? <span className="downloads-workbench-badge">{stagedCount}</span> : null}
      </button>
      <button type="button" className={`small ${mode === 'history' ? 'primary' : 'secondary'}`}
        onClick={() => openDrawer('history')}>
        {t('Transfer history')}
      </button>
    </div>

    {mode !== 'none' && <div className="workbench-sheet-backdrop" role="dialog" aria-modal="true" aria-label={t('Downloads workbench')}
      onClick={e => { if (e.target === e.currentTarget) setMode('none'); }}>
      <section className="workbench-sheet workbench-drawer">
        <div className="workbench-sheet-head">
          <div>
            <h3>{t('Downloads workbench')}</h3>
            <p className="muted">{t('Batch film lists, canonical media imports, and transfer history without leaving your queue.')}</p>
          </div>
          <button type="button" className="icon-button small secondary" aria-label={t('Close')} onClick={() => setMode('none')}>×</button>
        </div>
        <div className="workbench-sheet-tabs" role="tablist" aria-label={t('Download tools')}>
          <button type="button" role="tab" aria-selected={mode === 'batch-list'} className={`small ${mode === 'batch-list' ? 'primary' : 'secondary'}`} onClick={() => setMode('batch-list')}>{t('Batch film list')}</button>
          <button type="button" role="tab" aria-selected={mode === 'batch-import'} className={`small ${mode === 'batch-import' ? 'primary' : 'secondary'}`} onClick={() => { setMode('none'); void openBatchImport(); }}>{t('Batch import ready')}{stagedCount > 0 ? ` (${stagedCount})` : ''}</button>
          <button type="button" role="tab" aria-selected={mode === 'history'} className={`small ${mode === 'history' ? 'primary' : 'secondary'}`} onClick={() => { setMode('history'); void loadHistory(); }}>{t('Transfer history')}</button>
        </div>
        <div className="workbench-sheet-body">
          {mode === 'batch-list' && <>
            <div className="settings-grid">
              <label>{t('Quality')}
                <select value={filmQuality} onChange={e => setFilmQuality(e.currentTarget.value)}>
                  <option value="1080p">1080p</option>
                  <option value="2160p">2160p (4K)</option>
                  <option value="720p">720p</option>
                  <option value="any">{t('Any')}</option>
                </select>
              </label>
              <label>{t('Video codec')}
                <select value={filmCodec} onChange={e => setFilmCodec(e.currentTarget.value)}>
                  <option value="x265">x265 / HEVC</option>
                  <option value="x264">x264 / H.264</option>
                  <option value="any">{t('Any')}</option>
                </select>
              </label>
              <label>{t('Max file size (GiB)')}
                <input type="number" min="0.5" max="50" step="0.5" value={filmMaxGiB} onChange={e => setFilmMaxGiB(e.currentTarget.value)} />
              </label>
            </div>
            <label className="cleanup-row">
              <input type="checkbox" checked={filmPreferYts} onChange={e => setFilmPreferYts(e.currentTarget.checked)} />
              <span>{t('Prefer YTS releases when available')}</span>
            </label>
            <label className="csv-import-label">
              {t('Film list (Title (Year), up to 50 per batch)')}
              <textarea rows={5} value={filmListText} onChange={e => setFilmListText(e.currentTarget.value)} placeholder="Minari (2020)&#10;Drive My Car (2021)&#10;Anora (2024)" />
            </label>
            <div className="settings-inline-actions">
              <button type="button" className="small primary" disabled={filmBusy || !filmListText.trim()} onClick={() => void searchFilmList()}>{t('Search list')}</button>
              {filmSelected.size > 0 && <button type="button" className="small secondary" disabled={filmBusy} onClick={() => void enqueueFilmList()}>{t`Queue selected (${filmSelected.size})`}</button>}
              {filmMsg && <span className="muted" role="status">{filmMsg}</span>}
            </div>
            {filmResults.length > 0 && <div className="storage-cleanup-list">
              {filmResults.map((row, idx) => <label key={`${row.title}:${row.year}`} className="cleanup-row">
                <input type="checkbox" disabled={row.owned || !row.match} checked={filmSelected.has(idx)} onChange={() => {
                  setFilmSelected(prev => { const n = new Set(prev); if (n.has(idx)) n.delete(idx); else n.add(idx); return n; });
                }} />
                <span>{row.title} ({row.year}) — <span className="muted">{row.owned ? t('Already in library') : row.match ? `[${row.match.provider}] ${bytes(row.match.size)} · S:${row.match.seeders}` : t('No matching source found')}</span></span>
              </label>)}
            </div>}
          </>}

          {mode === 'batch-import' && <>
            <div className="settings-inline-actions">
              <label className="cleanup-row">
                <input type="checkbox" checked={batchFetchSubs} onChange={e => setBatchFetchSubs(e.currentTarget.checked)} />
                <span>{t('Auto-fetch Chinese subtitles')}</span>
              </label>
              {batchPreview && batchPreview.ready.length > 0 && (
                <button type="button" className="small primary" disabled={batchBusy} onClick={() => void confirmBatchImport()}>
                  {t`Import all ready (${batchPreview.ready.length})`}
                </button>
              )}
            </div>
            {batchPreview && batchPreview.ready.length === 0 && <p className="muted">{t('No completed staged videos are waiting to import.')}</p>}
            {batchPreview && batchPreview.ready.length > 0 && <div className="storage-cleanup-list">
              {batchPreview.ready.slice(0, 30).map(r => <div key={r.itemId} className="workbench-row">
                <span className="workbench-row-title">✓ {r.title}</span>
                <span className="workbench-row-meta">{r.target} · {bytes(r.size)}</span>
              </div>)}
              {batchPreview.skipped.slice(0, 10).map(sk => <div key={sk.itemId} className="muted">✗ {sk.fileName}: {sk.reason}</div>)}
            </div>}
            {batchMsg && <p className="muted" role="status">{batchMsg}</p>}
          </>}

          {mode === 'history' && <>
            <div className="settings-inline-actions">
              <select aria-label={t('Filter outcome')} value={historyFilter} onChange={e => { const v = e.currentTarget.value; setHistoryFilter(v); void loadHistory(v); }}>
                <option value="">{t('All')}</option>
                <option value="completed">{t('Completed')}</option>
                <option value="replaced">{t('Source swapped')}</option>
                <option value="failed">{t('Failed')}</option>
              </select>
              <button type="button" className="small secondary" onClick={() => void loadHistory()}>{t('Refresh')}</button>
              {history.length > 0 && <button type="button" className="small danger" onClick={async () => {
                await request('/api/transfer-history', { method: 'DELETE' });
                setHistory([]);
              }}>{t('Clear')}</button>}
            </div>
            {history.length > 0 ? <div className="storage-cleanup-list">
              {history.slice(0, 40).map(h => <div key={h.id} className="workbench-row">
                <span className="workbench-row-title">[{h.outcome}] {h.name}</span>
                <span className="workbench-row-meta">{bytes(h.size)}{h.detail ? ` · ${h.detail}` : ''}</span>
              </div>)}
            </div> : <p className="muted">{t('No transfer history recorded yet.')}</p>}
          </>}
        </div>
      </section>
    </div>}
  </div>;
}
