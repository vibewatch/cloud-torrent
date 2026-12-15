import { useCallback, useEffect, useState } from 'react';
import { t } from './i18n.js';
import { actionIcon } from './icons.js';
import { openPromptDialog } from './prompt-dialog.js';
import { activeProfileId, errorMessage, request } from './utils.js';

export interface SavedFilterView {
  id: string;
  scope: 'discovery' | 'library';
  name: string;
  filters: Record<string, unknown>;
  sort?: string;
  createdAt?: number;
  updatedAt?: number;
}

interface Props {
  scope: 'discovery' | 'library';
  profileSeq: number;
  getCurrentSnapshot: () => { filters: Record<string, unknown>; sort: string };
  onApplyView: (view: SavedFilterView) => void;
  onNotice?: (msg: string, error?: boolean) => void;
}

export function SavedViewsBar({ scope, profileSeq, getCurrentSnapshot, onApplyView, onNotice }: Props) {
  const [views, setViews] = useState<SavedFilterView[]>([]);
  const [activeId, setActiveId] = useState('');
  const [saving, setSaving] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await request(`/api/saved-views?scope=${encodeURIComponent(scope)}`, { cache: 'no-store' });
      const data = await res.json() as { items?: SavedFilterView[] };
      setViews(Array.isArray(data.items) ? data.items : []);
    } catch {
      setViews([]);
    }
  }, [scope]);

  useEffect(() => {
    // Switching profiles clears any applied view from the previous profile (#44 isolation).
    setActiveId('');
    void load();
  }, [load, profileSeq]);

  const saveNewView = async () => {
    const name = (await openPromptDialog({
      title: t('Save current view'),
      placeholder: t('Name this saved view'),
      confirmLabel: t('Save'),
      requiredMessage: t('Enter a name for this saved view.'),
    }))?.trim() || '';
    if (!name) return;
    setSaving(true);
    try {
      const snap = getCurrentSnapshot();
      const res = await request('/api/saved-views', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ scope, name, filters: snap.filters, sort: snap.sort }),
      });
      const data = await res.json() as { item?: SavedFilterView };
      if (data.item) setActiveId(data.item.id);
      await load();
      onNotice?.(t`Saved view "${name}".`);
    } catch (err) {
      onNotice?.(errorMessage(err), true);
    } finally {
      setSaving(false);
    }
  };

  const updateActiveView = async () => {
    const cur = views.find(v => v.id === activeId);
    if (!cur) return;
    setSaving(true);
    try {
      const snap = getCurrentSnapshot();
      await request('/api/saved-views', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ id: cur.id, scope, name: cur.name, filters: snap.filters, sort: snap.sort }),
      });
      await load();
      onNotice?.(t`Updated view "${cur.name}".`);
    } catch (err) {
      onNotice?.(errorMessage(err), true);
    } finally {
      setSaving(false);
    }
  };

  const renameActiveView = async () => {
    const cur = views.find(v => v.id === activeId);
    if (!cur) return;
    const nextName = (await openPromptDialog({
      title: t('Rename saved view'),
      defaultValue: cur.name,
      placeholder: t('Name this saved view'),
      confirmLabel: t('Rename'),
      requiredMessage: t('Enter a name for this saved view.'),
    }))?.trim() || '';
    if (!nextName || nextName === cur.name) return;
    setSaving(true);
    try {
      await request('/api/saved-views', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ id: cur.id, scope, name: nextName, filters: cur.filters, sort: cur.sort || '' }),
      });
      await load();
      onNotice?.(t`Renamed view to "${nextName}".`);
    } catch (err) {
      onNotice?.(errorMessage(err), true);
    } finally {
      setSaving(false);
    }
  };

  const deleteView = async (v: SavedFilterView) => {
    setSaving(true);
    try {
      await request(`/api/saved-views/${encodeURIComponent(v.id)}`, { method: 'DELETE' });
      if (activeId === v.id) setActiveId('');
      await load();
      onNotice?.(t`Deleted saved view "${v.name}".`);
    } catch (err) {
      onNotice?.(errorMessage(err), true);
    } finally {
      setSaving(false);
    }
  };

  const activeView = views.find(v => v.id === activeId);

  return <div className="saved-views-bar" data-saved-views={scope} data-profile={activeProfileId()}>
    <span className="saved-views-label">{t('Saved views')}</span>
    <div className="saved-views-pills">
      {views.map(v => <span key={v.id} className="saved-view-pill-wrap">
        <button type="button" className={`small ${v.id === activeId ? 'primary' : 'secondary'}`}
          disabled={saving}
          aria-pressed={v.id === activeId}
          onClick={() => { setActiveId(v.id); onApplyView(v); }}>
          {v.name}
        </button>
        <button type="button" className="icon-button small secondary saved-view-del" aria-label={t`Delete ${v.name}`}
          disabled={saving} onClick={() => void deleteView(v)}>{actionIcon('close')}</button>
      </span>)}
      <button type="button" className="small secondary" data-action-save-view={scope} disabled={saving} onClick={() => void saveNewView()}>
        + {t('Save current view')}
      </button>
      {activeView && <>
        <button type="button" className="small secondary" disabled={saving} onClick={() => void updateActiveView()}>{t('Update view')}</button>
        <button type="button" className="small secondary" disabled={saving} onClick={() => void renameActiveView()}>{t('Rename')}</button>
      </>}
    </div>
  </div>;
}
