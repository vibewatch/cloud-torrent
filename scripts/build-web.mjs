import { copyFile, mkdir } from 'node:fs/promises';

const vendor = new URL('../web/assets/js/vendor/', import.meta.url);
const fonts = new URL('../web/assets/fonts/', import.meta.url);
await Promise.all([mkdir(vendor, { recursive: true }), mkdir(fonts, { recursive: true })]);
for (const [source, target] of [
  ['dist/hls.min.js', 'hls.min.js'],
  ['LICENSE', 'hls.LICENSE'],
]) {
  await copyFile(new URL(`../node_modules/hls.js/${source}`, import.meta.url), new URL(target, vendor));
}
await copyFile(
  new URL('../node_modules/@fontsource-variable/mona-sans/files/mona-sans-latin-wght-normal.woff2', import.meta.url),
  new URL('mona-sans-latin-wght-normal.woff2', fonts),
);
await copyFile(
  new URL('../node_modules/@fontsource-variable/mona-sans/LICENSE', import.meta.url),
  new URL('mona-sans.LICENSE', fonts),
);
console.log('Vendored hls.js, its license, and Mona Sans; static files are ready for Go embedding.');
