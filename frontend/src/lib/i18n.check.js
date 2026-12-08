// Run: node frontend/src/lib/i18n.check.js
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { get } from 'svelte/store';
import { parse, walk } from 'svelte/compiler';
import { t, setLocale, formatLogEntry } from './i18n/index.js';
import zh from './i18n/zh.js';
import en from './i18n/en.js';

const app = readFileSync(new URL('../App.svelte', import.meta.url), 'utf8');
const head = parse(app).html.children.find(n => n.type === 'Head');
const title = head.children.find(n => n.type === 'Title').children.find(n => n.type === 'MustacheTag').expression;
const titleExpression = app.slice(title.start, title.end);
const chat = readFileSync(new URL('../components/ChatPanel.svelte', import.meta.url), 'utf8');
const skills = readFileSync(new URL('../pages/Skills.svelte', import.meta.url), 'utf8');
const appCss = readFileSync(new URL('../app.css', import.meta.url), 'utf8');
const skillScopesSource = readFileSync(new URL('../../../internal/story/skills.go', import.meta.url), 'utf8');
const skillScopes = [...skillScopesSource.matchAll(/SkillScope\w+\s*=\s*"([^"]+)"/g)].map(([, scope]) => scope);
let sessionExpression;
walk(parse(chat).html, {
  enter(node) {
    if (node.type === 'MustacheTag') {
      const expression = chat.slice(node.expression.start, node.expression.end);
      if (expression.includes('chat.session.defaultTitle')) sessionExpression = expression;
    }
  },
});
assert.ok(sessionExpression, 'empty chat title must use the UI locale');
assert.deepEqual(Object.keys(zh).sort(), Object.keys(en).sort(), 'catalog keys must match');
assert.equal(zh['relations.edge.member'], '成员');
assert.equal(en['relations.edge.member'], 'Member of');
for (const scope of skillScopes) {
  assert.notEqual(zh[`skills.scope.${scope}`], undefined, `missing Chinese label for ${scope}`);
  assert.notEqual(en[`skills.scope.${scope}`], undefined, `missing English label for ${scope}`);
  assert.notEqual(zh[`skills.scope.${scope}`], scope, `Chinese label must be readable for ${scope}`);
  assert.notEqual(en[`skills.scope.${scope}`], scope, `English label must be readable for ${scope}`);
}
for (const phase of ['preparing', 'sending', 'waiting_model', 'receiving', 'post_processing', 'knowledge_sync', 'retry_wait']) {
  assert.notEqual(zh[`task.phase.${phase}`], undefined, `missing Chinese task phase ${phase}`);
  assert.notEqual(en[`task.phase.${phase}`], undefined, `missing English task phase ${phase}`);
  assert.notEqual(zh[`task.phase.${phase}.announce`], undefined, `missing Chinese announcement for ${phase}`);
  assert.notEqual(en[`task.phase.${phase}.announce`], undefined, `missing English announcement for ${phase}`);
}
assert.match(skills, /scope-tooltip/);
assert.match(skills, /data-scope=\{scope\}/);
assert.match(skills, /type="button"[^>]*scope-tooltip/);
assert.match(appCss, /\.scope-tooltip:hover::after, \.scope-tooltip:focus-visible::after/);
const writing = readFileSync(new URL('../pages/Writing.svelte', import.meta.url), 'utf8');
assert.match(writing, /streamingPreviewText\(\$streamingContent\)/);
assert.match(writing, /reading-area w-full/);
const taskActivity = readFileSync(new URL('../components/TaskActivityIndicator.svelte', import.meta.url), 'utf8');
assert.match(taskActivity, /aria-live="polite"/);
assert.match(taskActivity, /phase_started_at/);

for (const [lang, windowTitle, chatTitle, placeholder] of [
  ['en', 'AI Novel Generator', 'New chat', 'No session selected'],
  ['zh', 'AI 小说写手', '新会话', '未选择会话'],
  ['en', 'AI Novel Generator', 'New chat', 'No session selected'],
]) {
  setLocale(lang);
  const context = vm.createContext({ $t: get(t), $currentChatSession: { title: '新会话' }, msgs: [] });
  assert.equal(vm.runInContext(titleExpression, context), windowTitle);
  assert.equal(vm.runInContext(sessionExpression, context), chatTitle, 'legacy empty sessions must translate too');
  context.$currentChatSession = { title: '用户写的标题' };
  context.msgs = [{ role: 'user', content: '用户写的标题' }];
  assert.equal(vm.runInContext(sessionExpression, context), '用户写的标题', 'user text must stay unchanged');
  context.$currentChatSession = null;
  context.msgs = [];
  assert.equal(vm.runInContext(sessionExpression, context), placeholder);
}
assert.equal(formatLogEntry({ msg_key: 'log.agent_step_messages', msg_args: ['1', '10', '3', '[system user]'] }, 'en'),
  '[Agent] Step 1/10: 3 messages: [system user]');
assert.equal(formatLogEntry({ msg_key: 'log.agent_step_tool_done', msg_args: ['2', 'search_project', '原文'] }, 'en'),
  '[Agent] Step 2: Tool search_project completed. Result: 原文');
console.log('i18n.check.js: ok');
