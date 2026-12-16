import { useCallback, useEffect, useState } from 'react';
import { SwitchField } from './controls.js';
import { t } from './i18n.js';
import { actionIcon } from './icons.js';
import { EmptyState, SkeletonRows } from './ui-primitives.js';
import { bytes, errorMessage, request } from './utils.js';

type DrawerMode = 'none' | 'batch-list' | 'batch-import' | 'history';

interface BatchReadyItem {
  itemId: string;
  title: string;
  fileName?: string;
  source?: string;
  target: string;
  size: number;
  token: string;
}

interface BatchSkippedItem {
  itemId: string;
  fileName: string;
  source?: string;
  kind?: 'conflict' | 'blocked' | 'unresolved';
  reason: string;
}

interface BatchPreviewPayload {
  ready: BatchReadyItem[];
  skipped: BatchSkippedItem[];
  counts?: { ready: number; conflicts: number; unresolved: number; skipped: number; total: number };
}

export function DownloadsWorkbench({ onImported }: { onImported?: () => void }) {
  const [mode, setMode] = useState<DrawerMode>('none');
  const [stagedCount, setStagedCount] = useState<number>(0);

  // Batch Import state (#41: full preview & explicit per-item selection)
  const [batchPreview, setBatchPreview] = useState<BatchPreviewPayload | null>(null);
  const [batchSelected, setBatchSelected] = useState<Set<string>>(new Set());
  const [batchFetchSubs, setBatchFetchSubs] = useState(true);
  const [batchBusy, setBatchBusy] = useState(false);
  const [batchMsg, setBatchMsg] = useState<{ text: string; error?: boolean } | null>(null);
  const [batchStale, setBatchStale] = useState(false);
  const [batchResult, setBatchResult] = useState<{ imported: string[]; failed: Record<string, string> } | null>(null);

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
  const [filmMsg, setFilmMsg] = useState<{ text: string; error?: boolean } | null>(null);

  // Transfer History state
  const [history, setHistory] = useState<{ id: string; name: string; size: number; outcome: string; detail?: string; finishedAt: number }[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);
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

  const loadBatchPreview = useCallback(async () => {
    setBatchBusy(true); setBatchMsg(null); setBatchStale(false);
    try {
      const res = await request('/api/media-library/batch-import/preview');
      const data = await res.json() as BatchPreviewPayload;
      const ready = Array.isArray(data.ready) ? data.ready : [];
      const skipped = Array.isArray(data.skipped) ? data.skipped : [];
      setBatchPreview({ ready, skipped, counts: data.counts });
      setBatchSelected(new Set(ready.map(r => r.itemId)));
      setStagedCount(ready.length);
    } catch (err) { setBatchMsg({ text: errorMessage(err), error: true }); }
    finally { setBatchBusy(false); }
  }, []);

  const openBatchImport = useCallback(async () => {
    setMode('batch-import');
    setBatchResult(null);
    await loadBatchPreview();
  }, [loadBatchPreview]);

  useEffect(() => {
    const onOpenWorkbench = (event: Event) => {
      const detail = (event as CustomEvent<{ mode?: DrawerMode }>).detail;
      if (detail?.mode === 'batch-import') {
        void openBatchImport();
      } else if (detail?.mode === 'batch-list') {
        setMode('batch-list');
      } else if (detail?.mode === 'history') {
        setMode('history');
      }
    };
    window.addEventListener('cloud-torrent:open-workbench', onOpenWorkbench);
    return () => window.removeEventListener('cloud-torrent:open-workbench', onOpenWorkbench);
  }, [openBatchImport]);

  const confirmBatchImport = async () => {
    if (!batchPreview) return;
    const chosen = batchPreview.ready.filter(r => batchSelected.has(r.itemId));
    if (chosen.length === 0) return;
    setBatchBusy(true); setBatchMsg(null); setBatchStale(false); setBatchResult(null);
    try {
      const res = await request('/api/media-library/batch-import/confirm', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          items: chosen.map(r => ({ itemId: r.itemId, token: r.token })),
          fetchSubtitles: batchFetchSubs,
        }),
      });
      const data = await res.json() as { imported?: string[]; failed?: Record<string, string>; stale?: boolean };
      const imported = Array.isArray(data.imported) ? data.imported : [];
      const failed = data.failed && typeof data.failed === 'object' ? data.failed : {};
      const failCount = Object.keys(failed).length;
      setBatchResult({ imported, failed });
      setBatchStale(Boolean(data.stale));
      if (data.stale) {
        setBatchMsg({ text: t`Preview became stale (${imported.length} imported, ${failCount} failed). Refresh preview before retrying.`, error: true });
      } else if (failCount > 0) {
        setBatchMsg({ text: t`Imported ${imported.length} item(s); ${failCount} failed.`, error: true });
      } else {
        setBatchMsg({ text: t`Batch import queued ${imported.length} item(s).` });
      }
      if (imported.length > 0) {
        const importedSet = new Set(imported);
        const remaining = batchPreview.ready.filter(r => !importedSet.has(r.itemId));
        setBatchPreview({ ...batchPreview, ready: remaining });
        setBatchSelected(prev => new Set([...prev].filter(id => !importedSet.has(id))));
        setStagedCount(remaining.length);
        onImported?.();
      }
    } catch (err) { setBatchMsg({ text: errorMessage(err), error: true }); }
    finally { setBatchBusy(false); }
  };

  const searchFilmList = async () => {
    if (!filmListText.trim()) return;
    setFilmBusy(true); setFilmMsg(null);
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
      setFilmMsg({ text: t`Matched ${sel.size} of ${rows.length} film(s).` });
    } catch (err) { setFilmMsg({ text: errorMessage(err), error: true }); }
    finally { setFilmBusy(false); }
  };

  const enqueueFilmList = async () => {
    const items = [...filmSelected].map(idx => filmResults[idx]?.match).filter(Boolean).map(m => ({ magnet: m!.magnet, size: m!.size }));
    if (items.length === 0) return;
    setFilmBusy(true); setFilmMsg(null);
    try {
      const res = await request('/api/batch-list/enqueue', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ items }),
      });
      const data = await res.json() as { queued: number; deferred: number };
      setFilmMsg({ text: t`Queued ${data.queued} film(s), deferred ${data.deferred} due to disk cap.` });
      onImported?.();
    } catch (err) { setFilmMsg({ text: errorMessage(err), error: true }); }
    finally { setFilmBusy(false); }
  };

  const loadHistory = async (outcome = historyFilter) => {
    setHistoryLoading(true);
    try {
      const q = outcome ? `?outcome=${encodeURIComponent(outcome)}` : '';
      const res = await request(`/api/transfer-history${q}`);
      const data = await res.json() as { items: typeof history };
      setHistory(data.items || []);
    } catch { /* ignore */ }
    finally { setHistoryLoading(false); }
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

  const readyItems = batchPreview?.ready ?? [];
  const skippedItems = batchPreview?.skipped ?? [];
  const conflictCount = batchPreview?.counts?.conflicts ?? skippedItems.filter(s => s.kind === 'conflict').length;
  const unresolvedCount = batchPreview?.counts?.unresolved ?? (skippedItems.length - conflictCount);
  const selectedReadyCount = readyItems.filter(r => batchSelected.has(r.itemId)).length;

  return <div className="downloads-workbench">
    <div className="downloads-workbench-bar" role="toolbar" aria-label={t('Download tools')}>
      <button id="downloads-workbench-trigger" type="button" className={`${mode !== 'none' ? 'primary' : 'secondary'}`}
        title={t('Batch film list, batch import & transfer history')}
        onClick={() => openDrawer(mode !== 'none' ? 'none' : (stagedCount > 0 ? 'batch-import' : 'batch-list'))}>
        {t('Tools')}{stagedCount > 0 ? <span className="downloads-workbench-badge">{stagedCount}</span> : null}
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
          <button type="button" className="icon-button small secondary" aria-label={t('Close')} title={t('Close')} onClick={() => setMode('none')}>{actionIcon('close')}</button>
        </div>
        <div className="workbench-sheet-tabs" role="tablist" aria-label={t('Download tools')}>
          <button type="button" role="tab" aria-selected={mode === 'batch-list'} className={`small ${mode === 'batch-list' ? 'primary' : 'secondary'}`} onClick={() => setMode('batch-list')}>{t('Batch film list')}</button>
          <button type="button" role="tab" aria-selected={mode === 'batch-import'} className={`small ${mode === 'batch-import' ? 'primary' : 'secondary'}`} onClick={() => void openBatchImport()}>{t('Batch import ready')}{stagedCount > 0 ? ` (${stagedCount})` : ''}</button>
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
            <SwitchField name="filmPreferYts" checked={filmPreferYts} onChange={e => setFilmPreferYts(e.currentTarget.checked)}>
              {t('Prefer YTS releases when available')}
            </SwitchField>
            <label className="csv-import-label">
              {t('Film list (Title (Year), up to 50 per batch)')}
              <textarea rows={5} value={filmListText} onChange={e => setFilmListText(e.currentTarget.value)} placeholder="Minari (2020)&#10;Drive My Car (2021)&#10;Anora (2024)" />
            </label>
            <div className="settings-inline-actions">
              <button type="button" className="small primary" disabled={filmBusy || !filmListText.trim()} onClick={() => void searchFilmList()}>{t('Search list')}</button>
              {filmSelected.size > 0 && <button type="button" className="small secondary" disabled={filmBusy} onClick={() => void enqueueFilmList()}>{t`Queue selected (${filmSelected.size})`}</button>}
              {filmMsg && <span className={filmMsg.error ? 'torrent-error' : 'muted'} role={filmMsg.error ? 'alert' : 'status'}>{filmMsg.text}</span>}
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
            {batchBusy && !batchPreview && <SkeletonRows count={4} label={t('Loading files…')} />}
            {batchPreview && <div className="workbench-summary-bar" role="status">
              <span className="badge">{t`Ready ${readyItems.length}`}</span>
              {conflictCount > 0 && <span className="status-pill" data-status="error">{t`Conflicts ${conflictCount}`}</span>}
              {unresolvedCount > 0 && <span className="status-pill" data-status="queued">{t`Needs review ${unresolvedCount}`}</span>}
            </div>}
            <div className="settings-inline-actions">
              <SwitchField name="batchFetchSubs" checked={batchFetchSubs} onChange={e => setBatchFetchSubs(e.currentTarget.checked)}>
                {t('Auto-fetch Chinese subtitles')}
              </SwitchField>
              <button type="button" className="small secondary" disabled={batchBusy} onClick={() => void loadBatchPreview()}>
                {t('Refresh preview')}
              </button>
            </div>
            {readyItems.length > 0 && <div className="settings-inline-actions">
              <button type="button" className="small secondary" disabled={batchBusy}
                onClick={() => setBatchSelected(new Set(readyItems.map(r => r.itemId)))}>
                {t`Select all ready (${readyItems.length})`}
              </button>
              <button type="button" className="small secondary" disabled={batchBusy || selectedReadyCount === 0}
                onClick={() => setBatchSelected(new Set())}>
                {t('Clear selection')}
              </button>
              <button type="button" className="small primary" disabled={batchBusy || selectedReadyCount === 0}
                onClick={() => void confirmBatchImport()}>
                {t`Import selected (${selectedReadyCount})`}
              </button>
            </div>}
            {batchStale && <div className="inline-alert warning" role="alert">
              {t('Some preview tokens expired because files changed on disk. Refresh preview to review the latest plan before retrying.')}
            </div>}
            {batchPreview && readyItems.length === 0 && skippedItems.length === 0 && (
              <EmptyState compact icon="library" title={t('No completed staged videos are waiting to import.')} />
            )}
            {batchPreview && readyItems.length === 0 && skippedItems.length > 0 && (
              <p className="muted">{t('No items are ready for automatic import. Review the skipped items below.')}</p>
            )}
            {readyItems.length > 0 && <div className="workbench-full-list" aria-label={t('Ready to import')}>
              {readyItems.map(r => <label key={r.itemId} className="workbench-row workbench-check-row">
                <input type="checkbox" checked={batchSelected.has(r.itemId)} onChange={() => {
                  setBatchSelected(prev => {
                    const next = new Set(prev);
                    if (next.has(r.itemId)) next.delete(r.itemId);
                    else next.add(r.itemId);
                    return next;
                  });
                }} />
                <span className="workbench-row-copy">
                  <span className="workbench-row-title">{r.title}</span>
                  <span className="workbench-row-meta">{r.source || r.fileName || r.title} → {r.target} · {bytes(r.size)}</span>
                </span>
              </label>)}
            </div>}
            {skippedItems.length > 0 && <div className="workbench-skipped-section" aria-label={t('Skipped items')}>
              <h4>{t`Excluded & needs review (${skippedItems.length})`}</h4>
              <div className="workbench-full-list">
                {skippedItems.map(sk => <div key={sk.itemId} className="workbench-row">
                  <span className="workbench-row-copy">
                    <span className="workbench-row-title">{sk.fileName}</span>
                    <span className="workbench-row-meta">{sk.source ? `${sk.source} · ` : ''}{t(sk.reason)}</span>
                  </span>
                  <span className="status-pill" data-status={sk.kind === 'conflict' ? 'error' : 'queued'}>
                    {sk.kind === 'conflict' ? t('Conflict') : sk.kind === 'blocked' ? t('Blocked') : t('Needs review')}
                  </span>
                </div>)}
              </div>
            </div>}
            {batchResult && Object.keys(batchResult.failed).length > 0 && <div className="workbench-skipped-section" role="alert">
              <h4>{t`Failed items (${Object.keys(batchResult.failed).length})`}</h4>
              {Object.entries(batchResult.failed).map(([id, reason]) => (
                <div key={id} className="torrent-error">{id}: {reason}</div>
              ))}
            </div>}
            {batchMsg && <p className={batchMsg.error ? 'torrent-error' : 'muted'} role={batchMsg.error ? 'alert' : 'status'}>{batchMsg.text}</p>}
          </>}

          {mode === 'history' && <>
            <div className="settings-inline-actions">
              <select aria-label={t('Filter outcome')} value={historyFilter} onChange={e => { const v = e.currentTarget.value; setHistoryFilter(v); void loadHistory(v); }}>
                <option value="">{t('All')}</option>
                <option value="completed">{t('Completed')}</option>
                <option value="replaced">{t('Source swapped')}</option>
                <option value="rolled_back">{t('Rolled back')}</option>
                <option value="failed">{t('Failed')}</option>
              </select>
              <button type="button" className="small secondary" onClick={() => void loadHistory()}>{t('Refresh')}</button>
              {history.length > 0 && <button type="button" className="small danger" onClick={async () => {
                await request('/api/transfer-history', { method: 'DELETE' });
                setHistory([]);
              }}>{t('Clear')}</button>}
            </div>
            {historyLoading && history.length === 0 ? <SkeletonRows count={4} label={t('Loading files…')} /> :
              history.length > 0 ? <div className="storage-cleanup-list">
                {history.slice(0, 50).map(h => <div key={h.id} className="workbench-row">
                  <span className="workbench-row-title">[{h.outcome}] {h.name}</span>
                  <span className="workbench-row-meta">{bytes(h.size)}{h.detail ? ` · ${h.detail}` : ''}</span>
                </div>)}
              </div> : <EmptyState compact icon="activity" title={t('No transfer history recorded yet.')} />}
          </>}
        </div>
      </section>
    </div>}
  </div>;
}
