import { copyFile, mkdir } from 'node:fs/promises';

const vendor = new URL('../web/assets/js/vendor/', import.meta.url);
await mkdir(vendor, { recursive: true });
for (const [source, target] of [
  ['dist/hls.min.js', 'hls.min.js'],
  ['LICENSE', 'hls.LICENSE'],
]) {
  await copyFile(new URL(`../node_modules/hls.js/${source}`, import.meta.url), new URL(target, vendor));
}
console.log('Vendored hls.js and its license; static files are ready for Go embedding.');
