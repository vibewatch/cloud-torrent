import test from 'node:test';
import assert from 'node:assert/strict';
import { generateQrMatrix, qrCodeToSvg } from '../../web/src/qrcode.ts';

test('qrCodeToSvg encodes cloudtorrent:// pairing URI into valid square SVG QR matrix', () => {
  const uri = 'cloudtorrent://connect?url=https%3A%2F%2Fnas.example.com&lan=http%3A%2F%2F192.168.1.10%3A3000&name=Cinema';
  const matrix = generateQrMatrix(uri);
  assert.ok(matrix.length >= 29 && matrix.length <= 57, `expected QR version 3..10 matrix, got ${matrix.length}`);
  assert.equal(matrix.length, matrix[0].length, 'QR matrix must be square');
  // Top-left finder pattern outer border must be dark.
  for (let i = 0; i < 7; i++) {
    assert.equal(matrix[0][i], true);
    assert.equal(matrix[6][i], true);
  }
  const svg = qrCodeToSvg(uri);
  assert.ok(svg.startsWith('<svg ') && svg.includes('viewBox=') && svg.includes('<path d="M'), 'must emit valid SVG');
});
