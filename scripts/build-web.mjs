import { copyFile, mkdir, rm } from 'node:fs/promises';

const licenses = new URL('../web/public/licenses/', import.meta.url);
const fonts = new URL('../web/public/fonts/', import.meta.url);
await Promise.all([mkdir(licenses, { recursive: true }), mkdir(fonts, { recursive: true })]);
await rm(new URL('../web/public/vendor/', import.meta.url), { recursive: true, force: true });
await rm(new URL('../web/assets/vendor/', import.meta.url), { recursive: true, force: true });
await rm(new URL('../web/assets/app/', import.meta.url), { recursive: true, force: true });
await rm(new URL('video.js.LICENSE', licenses), { force: true });
for (const [dependency, license, outName] of [
  ['@videojs/html', 'LICENSE', 'videojs-html.LICENSE'],
  ['@videojs/hlsjs-video', 'LICENSE', 'videojs-hlsjs-video.LICENSE'],
  ['hls.js', 'LICENSE', 'hls.js.LICENSE'],
  ['react', 'LICENSE', 'react.LICENSE'],
  ['react-dom', 'LICENSE', 'react-dom.LICENSE'],
]) {
  await copyFile(new URL(`../node_modules/${dependency}/${license}`, import.meta.url), new URL(outName, licenses));
}
await copyFile(
  new URL('../node_modules/@fontsource-variable/mona-sans/files/mona-sans-latin-wght-normal.woff2', import.meta.url),
  new URL('mona-sans-latin-wght-normal.woff2', fonts),
);
await copyFile(
  new URL('../node_modules/@fontsource-variable/mona-sans/LICENSE', import.meta.url),
  new URL('mona-sans.LICENSE', fonts),
);
await copyFile(
  new URL('../node_modules/@fontsource-variable/noto-sans-sc/LICENSE', import.meta.url),
  new URL('noto-sans-sc.LICENSE', fonts),
);
console.log('Prepared local fonts and dependency licenses for the embedded React build.');
