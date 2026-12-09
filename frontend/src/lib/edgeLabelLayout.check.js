import assert from 'node:assert/strict';
import { arrangeEdgeLabels } from './edgeLabelLayout.js';

const labels = arrangeEdgeLabels([
  { id: 'first', x: 40, y: 60, dx: 100, dy: 0, width: 55 },
  { id: 'second', x: 40, y: 60, dx: 100, dy: 0, width: 55 },
  { id: 'distant', x: 240, y: 60, dx: 100, dy: 0, width: 45 },
]);

assert.equal(labels.every(label => label.visible), true);
assert.notEqual(labels[0].y, labels[1].y, 'overlapping edge labels move apart');
assert.equal(labels[2].x, 240, 'labels without a collision stay on the edge midpoint');
assert.equal(labels[2].y, 60);
for (let i = 0; i < labels.length; i++) {
  for (let j = i + 1; j < labels.length; j++) {
    const a = labels[i], b = labels[j];
    const overlaps = a.x - a.width / 2 < b.x + b.width / 2 && a.x + a.width / 2 > b.x - b.width / 2 && a.y - a.height / 2 < b.y + b.height / 2 && a.y + a.height / 2 > b.y - b.height / 2;
    assert.equal(overlaps, false, 'visible label boxes do not overlap');
  }
}
console.log('edgeLabelLayout.check.js: ok');
