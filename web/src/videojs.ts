import type VideoJS from 'video.js';

// Keep the official prebuilt player as a local script, with npm's full TS API.
// This avoids parsing and duplicating its large codec/runtime bundle in Vite.
const videojs = (window as Window & { videojs?: typeof VideoJS }).videojs;
if (!videojs) throw new Error('The local Video.js runtime failed to load.');
export default videojs;
