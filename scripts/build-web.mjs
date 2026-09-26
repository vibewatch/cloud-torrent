import { copyFile, mkdir, rm } from 'node:fs/promises';

const vendor = new URL('../web/assets/js/vendor/', import.meta.url);
const css = new URL('../web/assets/css/', import.meta.url);
const fonts = new URL('../web/assets/fonts/', import.meta.url);
await Promise.all([mkdir(vendor, { recursive: true }), mkdir(css, { recursive: true }), mkdir(fonts, { recursive: true })]);
await Promise.all([
  rm(new URL('hls.min.js', vendor), { force: true }),
  rm(new URL('hls.LICENSE', vendor), { force: true }),
]);
for (const [source, target] of [
  ['dist/video.min.js', 'video.min.js'],
  ['dist/lang/zh-CN.js', 'video-zh-CN.js'],
  ['LICENSE', 'video.LICENSE'],
]) {
  await copyFile(new URL(`../node_modules/video.js/${source}`, import.meta.url), new URL(target, vendor));
}
await copyFile(new URL('../node_modules/video.js/dist/video-js.min.css', import.meta.url), new URL('video-js.min.css', css));
await copyFile(
  new URL('../node_modules/@fontsource-variable/mona-sans/files/mona-sans-latin-wght-normal.woff2', import.meta.url),
  new URL('mona-sans-latin-wght-normal.woff2', fonts),
);
await copyFile(
  new URL('../node_modules/@fontsource-variable/mona-sans/LICENSE', import.meta.url),
  new URL('mona-sans.LICENSE', fonts),
);
console.log('Vendored Video.js, its license, and Mona Sans; static files are ready for Go embedding.');
