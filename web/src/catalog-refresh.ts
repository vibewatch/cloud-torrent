import { t } from './i18n';
import { errorMessage, request } from './utils';

export interface CatalogRefreshState {
  available: boolean;
  running: boolean;
  queued: boolean;
  outcome: '' | 'ok' | 'partial' | 'error' | 'canceled';
  startedAt?: string;
  finishedAt?: string;
  nextAttemptAt?: string;
  nextManualAt?: string;
  message?: string;
}

export function validCatalogRefresh(value: unknown): value is CatalogRefreshState {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false;
  const data = value as Record<string, unknown>;
  return ['available', 'running', 'queued'].every(key => typeof data[key] === 'boolean') &&
    typeof data.outcome === 'string' && ['', 'ok', 'partial', 'error', 'canceled'].includes(data.outcome) &&
    (data.message === undefined || typeof data.message === 'string') &&
    ['startedAt', 'finishedAt', 'nextAttemptAt', 'nextManualAt'].every(key =>
      data[key] === undefined || typeof data[key] === 'string' && Number.isFinite(Date.parse(data[key])));
}

export class CatalogRefresh {
  state?: CatalogRefreshState;
  busy = false;
  requestError = '';
  statusError = '';
  private checking?: Promise<void>;
  private timer?: number;
  private generation = 0;

  constructor(private visible: () => boolean, private changed: () => void, private finished: () => void) {
    document.addEventListener('visibilitychange', () => {
      if (this.visible()) void this.check();
      else window.clearTimeout(this.timer);
    });
  }

  get active(): boolean { return !!(this.state?.running || this.state?.queued); }
  get coolingDown(): boolean { return !!this.state?.nextManualAt && Date.parse(this.state.nextManualAt) > Date.now(); }
  get error(): string { return this.requestError || this.statusError; }

  private accept(state: CatalogRefreshState): void {
    const completed = !!this.state && !!state.finishedAt && state.finishedAt !== this.state.finishedAt && !state.running && !state.queued;
    this.state = state;
    this.statusError = '';
    if (this.active || completed) this.requestError = '';
    if (completed) this.finished();
  }

  check(manual = false): Promise<void> {
    if (this.checking) return this.checking;
    if (!this.visible()) return Promise.resolve();
    const generation = this.generation;
    this.checking = (async () => {
      try {
        const response = await request('/api/catalog/refresh', { cache: 'no-store', signal: AbortSignal.timeout(12000) });
        const data: unknown = await response.json();
        if (!validCatalogRefresh(data)) throw new Error(t('Invalid catalog refresh response.'));
        if (generation === this.generation) this.accept(data);
      } catch (error) {
        if (generation === this.generation) {
          if (!manual && this.state) {
            console.warn('[catalog-refresh] background status check failed:', errorMessage(error));
          } else {
            this.statusError = t`Catalog update status unavailable: ${errorMessage(error)}`;
          }
        }
      } finally {
        this.checking = undefined;
        this.changed();
        window.clearTimeout(this.timer);
        if (this.visible()) this.timer = window.setTimeout(() => void this.check(), this.active ? 5000 : 30000);
      }
    })();
    return this.checking;
  }

  async start(): Promise<void> {
    if (this.busy || this.active) return;
    this.busy = true;
    this.generation++;
    this.requestError = '';
    this.changed();
    try {
      const response = await request('/api/catalog/refresh', { method: 'POST', signal: AbortSignal.timeout(12000) });
      const data: unknown = await response.json();
      if (!validCatalogRefresh(data)) throw new Error(t('Invalid catalog refresh response.'));
      this.accept(data);
    } catch (error) {
      this.requestError = t`Catalog update could not be requested: ${errorMessage(error)}`;
    } finally {
      // Reconcile an ambiguous POST using a read; never replay the mutation automatically.
      await this.checking;
      await this.check(true);
      this.busy = false;
      this.changed();
    }
  }
}
