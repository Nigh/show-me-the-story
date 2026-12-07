import assert from 'node:assert/strict';
import { streamingPreviewText } from './streamPreview.js';

assert.equal(streamingPreviewText('one\n\ntwo\nthree\n\nfour'), 'two\n\nthree\n\nfour');
assert.equal(streamingPreviewText('  \n\none\n\n  '), 'one');
const longParagraph = 'x'.repeat(5000);
const tail = streamingPreviewText(`first\nsecond\nthird\n${longParagraph}`).split('\n\n');
assert.equal(tail.length, 3);
assert.equal(tail[2], longParagraph);
console.log('streamPreview.check.js: ok');
