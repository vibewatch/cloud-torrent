import { fixture } from './fixtures.mjs';

const image = '<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="900"><rect width="1600" height="900" fill="#30405a"/></svg>';
export async function organizedFixture(page, { language = 'en', audio = false, folder = false, importRequest, suggest, count = 3, downloadCount = 1, metadata = false } = {}) {
  const main = {
    id: 'staged', fileName: audio ? '02 - Song.flac' : 'The.Matrix.1999.1080p.BluRay.x264-SPARKS.mkv',
    mediaType: audio ? 'audio' : 'video', libraryCategory: audio ? 'music' : 'movie',
    contentState: 'ready', previewState: audio ? 'not-applicable' : 'ready', previewCount: audio ? 0 : 12,
    decision: 'undecided', deleteState: 'active', storageState: 'staged', locationId: 'downloads',
    organization: audio ? { category: 'music', title: 'Song', artist: 'Artist', album: 'Album', track: 2 } :
      { category: 'movie', title: 'The Matrix', year: 1999, resolution: '1080p', source: 'BluRay', codec: 'x264' },
    ...(metadata ? { catalog: { name: 'The Matrix', kind: 'movie', year: 1999, genres: ['Action'],
      summary: 'A film introduction.', stars: ['An actor'], director: ['A director'] } } : {}),
  };
  const downloads = [main, ...Array.from({ length: downloadCount - 1 }, (_, i) => ({
    ...main, id: `staged-${i + 1}`, fileName: `Download.${i + 1}.2026.1080p.BluRay.x264.mkv`,
  }))];
  const items = [...downloads, ...Array.from({ length: count }, (_, i) => ({
    ...main, id: `stored-${i}`, fileName: `Stored ${i}.${i === 2 ? 'flac' : 'mp4'}`,
    storageState: 'stored', locationId: 'library-root', location: 'Main library', organization: undefined,
    mediaType: i === 2 ? 'audio' : 'video', libraryCategory: i === 2 ? 'music' : i === 1 ? 'series' : 'movie',
    previewState: i === 2 ? 'not-applicable' : 'ready', libraryTitle: `Stored ${i}`,
  }))];
  let suggested = false;
  const f = await fixture(page, {
    language, url: '/?view=library', state: { Capabilities: { Library: true }, Torrents: {} },
    library: route => route.fulfill({ json: { path: '', total: downloads.length, items: downloads.map((item, index) => ({
      Name: folder ? index === 0 ? 'Bundle' : `Bundle ${index + 1}` : item.fileName,
      Path: folder ? index === 0 ? 'Bundle' : `Bundle ${index + 1}` : item.fileName, Ready: true, Directory: folder,
      Review: { ID: item.id, State: 'ready', Decision: item.decision },
    })) } }),
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') return route.fulfill({ json: {
        items, locations: [{ id: 'library-root', name: 'Main library' }],
      } });
      if (url.pathname.endsWith('/import')) {
        if (importRequest) return importRequest(route, url, main);
        if (url.searchParams.has('suggest')) {
          suggested = true;
          return suggest ? suggest(route) : route.fulfill({ json: main.organization });
        }
        const naming = route.request().method() === 'POST' ? route.request().postDataJSON().naming : Object.fromEntries(url.searchParams);
        for (const key of ['year', 'season', 'episode', 'track', 'disc']) if (naming[key] != null) naming[key] = Number(naming[key]);
        const target = `Movies/${naming.title} (${naming.year})/${naming.title.replaceAll(' ', '.')}.${naming.year}.1080p.BluRay.x264.mkv`;
        const plan = { naming, scope: url.searchParams.get('scope') || 'file', destination: '/media',
          files: [{ id: main.id, source: main.fileName, target, category: naming.category }], token: 'a'.repeat(64) };
        if (route.request().method() === 'POST') {
          Object.assign(main, { storageState: 'stored', locationId: 'library-root', location: 'Main library', decision: 'kept',
            libraryTitle: 'The Matrix', fileName: 'The.Matrix.1999.1080p.BluRay.x264.mkv' });
          return route.fulfill({ json: plan });
        }
        return route.fulfill({ json: plan });
      }
      if (url.pathname.endsWith('/metadata')) {
        const itemId = decodeURIComponent(url.pathname.split('/')[3]);
        const target = items.find(entry => entry.id === itemId);
        if (route.request().method() === 'GET') {
          return route.fulfill({ json: {
            query: url.searchParams.get('q') || '',
            kind: url.searchParams.get('kind') || 'movie',
            candidates: [{
              id: 'tt29567915',
              name: 'Fall 2',
              year: 2026,
              kind: 'movie',
              rating: 6.4,
              runtime: 98,
              genres: ['Thriller'],
              director: ['Michael Spierig', 'Peter Spierig'],
              stars: ['Harriet Slater', 'Arsema Thomas'],
              summary: 'Hunter and a new climber face a deadly climb.',
              poster: '/api/media-library/staged/previews/1',
              source: 'IMDb',
            }],
          } });
        }
        const body = route.request().postDataJSON();
        if (target) {
          target.catalog = {
            id: body.id || 'tt29567915',
            name: 'Fall 2',
            kind: body.kind || 'movie',
            year: 2026,
            rating: 6.4,
            runtime: 98,
            genres: ['Thriller'],
            director: ['Michael Spierig', 'Peter Spierig'],
            stars: ['Harriet Slater', 'Arsema Thomas'],
            summary: 'Hunter and a new climber face a deadly climb.',
            poster: '/api/media-library/staged/previews/1',
          };
        }
        return route.fulfill({ json: { updated: 1, item: target } });
      }
      if (url.pathname.endsWith('/previews')) return route.fulfill({ json: {
        status: 'ready', images: Array.from({ length: 12 }, (_, i) => ({ index: i + 1, url: `/api/media-library/staged/previews/${i + 1}` })),
      } });
      return route.fulfill({ contentType: 'image/svg+xml', body: image });
    },
  });
  return { ...f, main, items, suggested: () => suggested };
}
