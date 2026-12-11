import { t } from './i18n.js';
export interface SearchCategory { id: number; name: string; parent?: number; provider?: string }
export interface SearchProvider {
  id: string;
  name: string;
  protocol?: string;
  categories?: number[];
  categoryFiltering?: string;
  domains?: string[];
  weight?: number;
  status?: string;
  latencyMs?: number;
  preferredHost?: string;
}
export interface SearchOptions {
  providers: SearchProvider[];
  categories: SearchCategory[];
  healthyTrackers?: number;
  kadContacts?: number;
  kadVerifiedContacts?: number;
  ed2kServers?: number;
}
export function searchCategoryMaps(options: SearchOptions) {
  const invalid = () => { throw new Error(t('Invalid search filter response.')); };
  if (!options || !Array.isArray(options.providers) || !options.providers.length || !Array.isArray(options.categories) ||
    (options.healthyTrackers != null && (!Number.isSafeInteger(options.healthyTrackers) || options.healthyTrackers < 0)) ||
    (options.kadContacts != null && (!Number.isSafeInteger(options.kadContacts) || options.kadContacts < 0)) ||
    (options.kadVerifiedContacts != null && (!Number.isSafeInteger(options.kadVerifiedContacts) || options.kadVerifiedContacts < 0)) ||
    (options.ed2kServers != null && (!Number.isSafeInteger(options.ed2kServers) || options.ed2kServers < 0)) ||
    !options.providers.every(provider => provider && typeof provider.id === 'string' && provider.id &&
      typeof provider.name === 'string' && provider.name &&
      (provider.protocol == null || typeof provider.protocol === 'string') &&
      (provider.categories == null || Array.isArray(provider.categories) && provider.categories.every(Number.isSafeInteger)) &&
      (provider.domains == null || Array.isArray(provider.domains) && provider.domains.every(domain => typeof domain === 'string')) &&
      (provider.weight == null || typeof provider.weight === 'number' && Number.isFinite(provider.weight)) &&
      (provider.status == null || typeof provider.status === 'string') &&
      (provider.latencyMs == null || typeof provider.latencyMs === 'number' && Number.isFinite(provider.latencyMs)) &&
      (provider.preferredHost == null || typeof provider.preferredHost === 'string')) ||
    !options.categories.every(category => category && Number.isSafeInteger(category.id) && category.id > 0 &&
      typeof category.name === 'string' && category.name)) invalid();
  const providers = new Map(options.providers.map(provider => [provider.id, provider]));
  const categories = new Map(options.categories.map(category => [category.id, category]));
  if (providers.size !== options.providers.length || categories.size !== options.categories.length) invalid();
  for (const provider of providers.values()) {
    if ((provider.categories || []).some(id => !categories.has(id))) invalid();
  }
  for (const category of categories.values()) {
    if (category.provider != null && !providers.has(category.provider)) invalid();
    const seen = new Set();
    let current: SearchCategory | undefined = category;
    while (current) {
      if (seen.has(current.id)) invalid();
      seen.add(current.id);
      if (current.parent == null) break;
      if (!Number.isSafeInteger(current.parent) || !categories.has(current.parent)) invalid();
      const parent: SearchCategory = categories.get(current.parent)!;
      if (parent.provider != null && parent.provider !== current.provider) invalid();
      current = parent;
    }
  }
  return { providers, categories };
}

function categoryLineage(categories: Map<number, SearchCategory>, id: number) {
  const lineage: SearchCategory[] = [], seen = new Set<number>();
  for (let category = categories.get(id); category && !seen.has(category.id); category = category.parent == null ? undefined : categories.get(category.parent)) {
    lineage.push(category);
    seen.add(category.id);
  }
  return lineage;
}

export function searchCategoryLabel(categories: Map<number, SearchCategory>, id: number) {
  const lineage = categoryLineage(categories, id);
  if (!lineage.length) return '';
  let label = lineage[0].name;
  if (!lineage[0].provider) return t(label);
  for (const parent of lineage.slice(1)) {
    if (parent.provider !== lineage[0].provider) break;
    if (label !== parent.name && !label.startsWith(`${parent.name} / `)) label = `${parent.name} / ${label}`;
  }
  return label.split(' / ').map(part => t(part)).join(' / ');
}

export function searchResultCategoryLabels(categories: Map<number, SearchCategory>, ids: number[] = []) {
  const known = [...new Set(ids)].map(id => categories.get(id)).filter((category): category is SearchCategory => !!category);
  const native = known.filter(category => category.provider != null);
  const choices = native.length ? native : known;
  const ancestors = new Set(choices.flatMap(category => categoryLineage(categories, category.id).slice(1).map(parent => parent.id)));
  return [...new Set(choices.filter(category => !ancestors.has(category.id)).map(category => searchCategoryLabel(categories, category.id)))];
}
