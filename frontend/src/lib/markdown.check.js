import assert from 'node:assert/strict';
import { escapeHtml } from './markdown.js';

assert.equal(escapeHtml('<img src=x onerror=1>'), '&lt;img src=x onerror=1&gt;');
assert.equal(escapeHtml('&"\''), '&amp;&quot;&#39;');
assert.doesNotMatch(escapeHtml('<script>alert(1)</script>'), /<script>/);
console.log('markdown.check.js: ok');
