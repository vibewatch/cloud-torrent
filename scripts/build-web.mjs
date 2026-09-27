import { copyFile, mkdir, rm } from 'node:fs/promises';

const licenses = new URL('../web/public/licenses/', import.meta.url);
const fonts = new URL('../web/public/fonts/', import.meta.url);
const vendor = new URL('../web/public/vendor/', import.meta.url);
await Promise.all([mkdir(licenses, { recursive: true }), mkdir(fonts, { recursive: true }), mkdir(vendor, { recursive: true })]);
await Promise.all([
  copyFile(new URL('../node_modules/video.js/dist/video.min.js', import.meta.url), new URL('video.min.js', vendor)),
  copyFile(new URL('../node_modules/video.js/dist/lang/zh-CN.js', import.meta.url), new URL('video-zh-CN.js', vendor)),
]);
await rm(new URL('../web/assets/app/', import.meta.url), { recursive: true, force: true });
for (const [dependency, license] of [['video.js', 'LICENSE'], ['react', 'LICENSE'], ['react-dom', 'LICENSE']]) {
  await copyFile(new URL(`../node_modules/${dependency}/${license}`, import.meta.url), new URL(`${dependency}.LICENSE`, licenses));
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
