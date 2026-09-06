import { element } from './dom.js';
import { fileKind } from './utils.js';

const paths = {
  folder: ['M3.5 6.5h6l2 2h9v9.5a2 2 0 0 1-2 2h-15a2 2 0 0 1-2-2V8.5a2 2 0 0 1 2-2Z'],
  'folder-open': ['M2.5 9h18l-2.2 9.1a2 2 0 0 1-1.95 1.55H4.15A2 2 0 0 1 2.2 17.2L2.5 9Z', 'M3.5 6.5h6l2 2h7'],
  file: ['M6 2.5h7l5 5v14H6z', 'M13 2.5v5h5'],
  video: ['M4 5h16v14H4z', 'm10 9 4 3-4 3z'],
  audio: ['M9 18V6l9-2v12', 'M9 18a3 2 0 1 1-3-2 3 2 0 0 1 3 2Zm9-2a3 2 0 1 1-3-2 3 2 0 0 1 3 2Z'],
  image: ['M4 5h16v14H4z', 'm5 15 3.5-4 3 3 2.5-3 5 5', 'M15.5 9h.01'],
  archive: ['M6 3h12v18H6z', 'M10 3v4h4V3', 'M10 11h4v4h-4z'],
  subtitle: ['M3 5h18v14H3z', 'M6 12h5M6 16h8M14 12h4'],
  torrent: ['M12 3v11', 'm8.5 10.5 3.5 3.5 3.5-3.5', 'M5 20h14'],
  document: ['M6 2.5h7l5 5v14H6z', 'M13 2.5v5h5', 'M9 12h6M9 16h6'],
};

export function fileIcon(path, directory, expanded = false) {
  const kind = directory ? expanded ? 'folder-open' : 'folder' : fileKind(path);
  return element('svg', {
    class: `library-icon library-icon-${kind}`, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor',
    'stroke-width': '1.8', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true', focusable: 'false',
  }, ...paths[kind].map(d => element('path', { d })));
}
