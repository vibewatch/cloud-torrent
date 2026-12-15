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

const actionPaths = {
  folder: paths.folder,
  browse: ['M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z'],
  library: ['M4 4v16M8 4v16M12 4v16', 'm16 4 4 16'],
  search: ['M15.5 15.5 21 21', 'M17 10a7 7 0 1 1-14 0 7 7 0 0 1 14 0'],
  preferences: ['m10 2h4l.6 3 2.1 1.2 2.9-.9 2 3.4-2.3 2v2.6l2.3 2-2 3.4-2.9-.9-2.1 1.2-.6 3h-4l-.6-3-2.1-1.2-2.9.9-2-3.4 2.3-2v-2.6l-2.3-2 2-3.4 2.9.9 2.1-1.2z', 'M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0'],
  close: ['m6 6 12 12M6 18 18 6'],
  previous: ['m15 5-7 7 7 7'],
  next: ['m9 5 7 7-7 7'],
  prevTrack: ['M6 5.5v13', 'M18.5 6.4 10 12l8.5 5.6V6.4Z'],
  nextTrack: ['M18 5.5v13', 'M5.5 6.4 14 12l-8.5 5.6V6.4Z'],
  audio: ['M4 13V9a8 8 0 0 1 16 0v4', 'M4 11H2v8h4v-8zM20 11h2v8h-4v-8z'],
  audioTrack: ['M4 10v4', 'M8 7v10', 'M12 4.5v15', 'M16 7v10', 'M20 10v4'],
  captions: ['M5 5h14a2.5 2.5 0 0 1 2.5 2.5v9A2.5 2.5 0 0 1 19 19H5a2.5 2.5 0 0 1-2.5-2.5v-9A2.5 2.5 0 0 1 5 5Z', 'M10.5 10.2a2.2 2.2 0 1 0 0 3.6', 'M17.2 10.2a2.2 2.2 0 1 0 0 3.6'],
  addCaptions: ['M13 19H3V5h18v7', 'M10 9H7v6h3M17 9h-3v4', 'M18 15v7M14.5 18.5h7'],
  compatible: ['m3 18 11-11 4 4L7 22z', 'm10 4 1-3 1 3 3 1-3 1-1 3-1-3-3-1z', 'M21 2v4M19 4h4'],
  settings: ['M4 7h16M4 17h16', 'M9 4v6M15 14v6'],
  studio: ['M4 6h5', 'M13 6h7', 'M9 6a2 2 0 1 0 4 0a2 2 0 1 0-4 0', 'M4 12h11', 'M19 12h1', 'M15 12a2 2 0 1 0 4 0a2 2 0 1 0-4 0', 'M4 18h3', 'M11 18h9', 'M7 18a2 2 0 1 0 4 0a2 2 0 1 0-4 0'],
  play: ['m9 7 8 5-8 5z'],
  download: ['M12 4v11', 'm7.5 10.5 4.5 4.5 4.5-4.5', 'M5 20h14'],
  delete: ['M4 7h16', 'M9 7V4h6v3', 'M6 7l1 13h10l1-13', 'M10 11v5M14 11v5'],
  pause: ['M8 6v12M16 6v12'],
  resume: ['m9 7 8 5-8 5z'],
  retry: ['M19 8a8 8 0 1 0 1 6', 'M19 3v5h-5'],
  plus: ['M12 5v14', 'M5 12h14'],
  pip: ['M4.5 5h15A2.5 2.5 0 0 1 22 7.5v9a2.5 2.5 0 0 1-2.5 2.5h-15A2.5 2.5 0 0 1 2 16.5v-9A2.5 2.5 0 0 1 4.5 5Z', 'M13.5 11.5h5.5a1 1 0 0 1 1 1v3.5a1 1 0 0 1-1 1h-5.5a1 1 0 0 1-1-1v-3.5a1 1 0 0 1 1-1Z', 'M6.5 9l3.5 3.5M10 9.5v3h-3'],
  camera: ['M4 8h3l2-2h6l2 2h3v11H4z', 'M15 13a3 3 0 1 1-6 0 3 3 0 0 1 6 0'],
  help: ['M12 21a9 9 0 1 1 0-18 9 9 0 0 1 0 18Z', 'M9.5 9.2a2.6 2.4 0 0 1 5 .8c0 1.6-2.5 2.1-2.5 3.5', 'M12 17h.01'],
  sparkles: ['M12 3l1.8 4.7L18.5 9.5l-4.7 1.8L12 16l-1.8-4.7L5.5 9.5l4.7-1.8Z', 'M19 15l.9 2.1L22 18l-2.1.9L19 21l-.9-2.1L16 18l2.1-.9Z'],
  globe: ['M12 21a9 9 0 1 1 0-18 9 9 0 0 1 0 18Z', 'M3.5 12h17', 'M12 3a14 14 0 0 1 0 18a14 14 0 0 1 0-18Z'],
  picture: ['M3 5h18v14H3z', 'M8.5 10a1.5 1.5 0 1 1 0-3 1.5 1.5 0 0 1 0 3Z', 'm4 17 5-5 3.5 3.5L16 12l4 5'],
  bookmark: ['M6 4h12v17l-6-4-6 4Z'],
  rotate: ['M4 12a8 8 0 1 1 2.3 5.6', 'M4 7v5h5'],
  loop: ['M17 2l4 4-4 4', 'M3 11V9a4 4 0 0 1 4-4h14', 'M7 22l-4-4 4-4', 'M21 13v2a4 4 0 0 1-4 4H3'],
  back: ['M19 12H5', 'M11 6l-6 6 6 6'],
  up: ['M12 19V5', 'M6 11l6-6 6 6'],
  priority: ['M5 5h14', 'M12 20V9', 'M7 14l5-5 5 5'],
  sortAsc: ['M12 19V5', 'M7 10l5-5 5 5'],
  sortDesc: ['M12 5v14', 'M7 14l5 5 5-5'],
  moveFolder: ['M3.5 6.5h6l2 2h9v9.5a2 2 0 0 1-2 2h-15a2 2 0 0 1-2-2V8.5a2 2 0 0 1 2-2Z', 'M11 14h6', 'M14.5 11.5 17 14l-2.5 2.5'],
  checklist: ['M10 6h10', 'M10 12h10', 'M10 18h10', 'M4 6l1.5 1.5L8 5', 'M4 12l1.5 1.5L8 11', 'M4 18l1.5 1.5L8 17'],
  check: ['M5 12.5l4.5 4.5L19 7.5'],
  external: ['M14 5h5v5', 'M10 14L19 5', 'M19 14v4a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1h4'],
  film: ['M4 6h16v12H4z', 'M8 6v12', 'M16 6v12', 'M4 10h4', 'M4 14h4', 'M16 10h4', 'M16 14h4'],
  tv: ['M4 6h16v11H4z', 'M9 20h6', 'M12 17v3'],
  music: ['M9 18V6l10-2v12', 'M9 18a2 2 0 1 1-4 0 2 2 0 0 1 4 0Z', 'M19 16a2 2 0 1 1-4 0 2 2 0 0 1 4 0Z'],
  star: ['M12 3.8l2.5 5.1 5.6.8-4.1 4 1 5.6L12 16.7 7 19.3l1-5.6-4.1-4 5.6-.8z'],
  activity: ['M3 12h4l2.5-6 5 12 2.5-6H21'],
  copy: ['M9 9h10v10H9z', 'M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1'],
  airplay: ['M5 17H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-1', 'M12 15l5 6H7l5-6Z'],
  skipForward: ['M5 5l8 7-8 7V5Z', 'M13 5l8 7-8 7V5Z'],
  eye: ['M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6Z', 'M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6Z'],
  sun: ['M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8Z', 'M12 2.5v2M12 19.5v2M4.5 12h-2M21.5 12h-2M6.7 6.7 5.3 5.3M18.7 18.7l-1.4-1.4M17.3 6.7l1.4-1.4M5.3 18.7l1.4-1.4'],
  moon: ['M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5Z'],
  clock: ['M12 21a9 9 0 1 1 0-18 9 9 0 0 1 0 18Z', 'M12 7v5l3.5 2'],
};

function icon(paths: string[], className: string) {
  return <svg className={className} viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">
    {paths.map(d => <path key={d} d={d} />)}
  </svg>;
}

export function fileIcon(path: string, directory = false, expanded = false) {
  const kind = directory ? expanded ? 'folder-open' : 'folder' : fileKind(path);
  return icon(paths[kind], `library-icon library-icon-${kind}`);
}

export type ActionIcon = keyof typeof actionPaths;
export function actionIcon(action: ActionIcon) {
  return icon(actionPaths[action], 'action-icon');
}

export function brandMark() {
  return (
    <svg className="brand-mark-svg" viewBox="0 0 64 64" fill="none" aria-hidden="true" focusable="false">
      <defs>
        <linearGradient id="ct-brand-bg" x1="6" y1="4" x2="58" y2="60" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#ff3b4a" />
          <stop offset="52%" stopColor="#e50914" />
          <stop offset="100%" stopColor="#8f040b" />
        </linearGradient>
        <linearGradient id="ct-brand-sheen" x1="10" y1="2" x2="46" y2="36" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#ffffff" stopOpacity="0.34" />
          <stop offset="55%" stopColor="#ffffff" stopOpacity="0.06" />
          <stop offset="100%" stopColor="#ffffff" stopOpacity="0" />
        </linearGradient>
      </defs>
      <rect x="1" y="1" width="62" height="62" rx="15" fill="url(#ct-brand-bg)" />
      <rect x="1" y="1" width="62" height="62" rx="15" fill="url(#ct-brand-sheen)" />
      <rect x="1.5" y="1.5" width="61" height="61" rx="14.5" stroke="#ffffff" strokeOpacity="0.22" strokeWidth="1.5" />
      <path d="M20.5 45.8h23.2c6.1 0 10.8-4.5 10.8-10.3 0-5.3-4-9.6-9.2-10.2-1.6-5.8-6.8-9.8-13-9.8-6.9 0-12.5 5.2-13.2 11.8-5.1.8-8.9 5.1-8.9 10.2 0 4.6 3.7 8.3 10.3 8.3Z" fill="#ffffff" />
      <path d="M29 28c0-1.2 1.3-2 2.4-1.4l9.1 5.3c1.1.6 1.1 2.1 0 2.7l-9.1 5.3c-1.1.6-2.4-.2-2.4-1.4V28Z" fill="#d90712" />
    </svg>
  );
}
