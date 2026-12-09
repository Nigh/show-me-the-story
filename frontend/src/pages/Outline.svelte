<script>
  import { api } from '../lib/api.js';
  import { progress, config, streamingContent, streamingChapterIdx, taskRunning, addToast, showConfirm, outlineCharacterSuggestions, outlineCharacterShowSuggestions, settings, currentProject } from '../lib/stores.js';
  import { t } from '../lib/i18n/index.js';
  import { onMount, tick } from 'svelte';
  import ConfigChangePanel from '../components/ConfigChangePanel.svelte';
  import StoryDataSummary from '../components/StoryDataSummary.svelte';

  const OUTLINE_FOCUS_KEY = 'showmethestory.outlineFocusChapter';

  function isOutlineEditable(ch) {
    return ch.status === 'pending' && !ch.content_rev && !ch.inherited;
  }

  $: p = $progress;
  $: displayTitle = $config?.story?.title || p?.title || '';
  $: chapters = p?.chapters || [];
  $: projectChapterCount = chapters.filter(ch => !ch.inherited).length;
  $: hasOutline = chapters.length > 0;
  $: hasAccepted = chapters.some(c => c.status === 'accepted');
  $: inOutlinePhase = p?.phase === 'outline';
  $: pendingCount = chapters.filter(c => c.status === 'pending').length;
  $: missingStorySetup = [
    ['type', $config?.story?.type], ['style', $config?.story?.writing_style], ['pov', $config?.story?.writing_pov],
  ].filter(([, value]) => !String(value || '').trim()).map(([key]) => key);
  $: entitySuggestions = p?.outline_entity_suggestions || [];
  $: pendingEntitySuggestions = entitySuggestions.filter(item => item.status === 'pending');
  $: entitySuggestionStatus = p?.outline_entity_status || '';

  $: statusMeta = {
    pending:  { label: $t('outline.status.pending'),  cls: 'badge-ghost' },
    writing:  { label: $t('outline.status.writing'),  cls: 'badge-warning' },
    review:   { label: $t('outline.status.review'),   cls: 'badge-info' },
    accepted: { label: $t('outline.status.accepted'), cls: 'badge-success' },
  };

  let reviseFeedback = '';
  let showRevise = false;

  // 内联编辑
  let drafts = {};
  let draftVersion = '';
  let conflicts = [];
  let checkingEdits = false;
  $: editCount = Object.keys(drafts).length;

  let draftProject = $currentProject;
  $: if ($currentProject !== draftProject) {
    draftProject = $currentProject;
    cancelEdit();
  }

  // Cast edit lines: "Name", "Name*", "Name|note", "Name*|note" (* = first appearance)
  function formatCharactersEdit(chars) {
    if (!chars?.length) return '';
    return chars.map(c => {
      let line = c.name || '';
      if (c.first_appearance) line += '*';
      if (c.note) line += '|' + c.note;
      return line;
    }).join('\n');
  }

  function parseCharactersEdit(text) {
    const out = [];
    const seen = new Set();
    for (const raw of (text || '').split('\n')) {
      const line = raw.trim();
      if (!line) continue;
      let namePart = line;
      let note = '';
      const bar = line.indexOf('|');
      if (bar >= 0) {
        namePart = line.slice(0, bar).trim();
        note = line.slice(bar + 1).trim();
      }
      let first = false;
      if (namePart.endsWith('*')) {
        first = true;
        namePart = namePart.slice(0, -1).trim();
      }
      if (!namePart || seen.has(namePart)) continue;
      seen.add(namePart);
      const entry = { name: namePart };
      if (first) entry.first_appearance = true;
      if (note) entry.note = note;
      out.push(entry);
    }
    return out;
  }

  // 导入续写
  let showImport = false;
  let importContent = '';
  let importPreview = null; // [{num,title,word_count,preview}]
  let importStatus = null;  // {active,total,cursor} 断点状态
  let continuationCount = 5;
  let setupPromptOpen = false, setupSkipped = false;
  let planningRequirements = "";
  let longTermDirection = "";
  let endingIntent = 'serial';
  let endingStyle = 'closed';
  let endingRequirements = '';
  let directionLoaded = false;
  $: if (p && !directionLoaded) { longTermDirection = p.long_term_direction || ''; directionLoaded = true; }
  let replacingBatch = null;
  let submittedBatch = null;
  $: batches = p?.outline_batches || [];
  $: failedEntityBatches = batches.filter(batch => p?.outline_entity_batch_statuses?.[batch.id] === 'failed' || (!Object.keys(p?.outline_entity_batch_statuses || {}).length && entitySuggestionStatus === 'failed' && batch.id === p?.outline_entity_batch_id));
  $: groups = [
    { id: 0, chapters: chapters.filter(ch => !batches.some(b => ch.num >= b.start_ch && ch.num <= b.end_ch)) },
    ...batches.map(b => ({ ...b, chapters: chapters.filter(ch => ch.num >= b.start_ch && ch.num <= b.end_ch) }))
  ].filter(g => g.chapters.length);
  $: batchActionKey = replacingBatch ? 'outline.batch.replan' : hasOutline ? 'outline.batch.generate' : 'outline.batch.first';
  $: batchStart = replacingBatch ? replacingBatch.start_ch : Math.max(0, ...chapters.map(ch => ch.num)) + 1;
  $: validCount = Number.isInteger(Number(continuationCount)) && continuationCount >= 1 && continuationCount <= 36;
  $: batchBlocked = $taskRunning || p?.book_status === 'completed' || chapters.some(ch => ch.status === 'writing' || ch.status === 'review');
  $: if (submittedBatch && batches.some(b => b.start_ch === submittedBatch.start && b.end_ch === submittedBatch.end && b.synopsis === submittedBatch.synopsis && b.revision === submittedBatch.revision)) {
    planningRequirements = ''; replacingBatch = null; submittedBatch = null;
    endingIntent = 'serial'; endingStyle = 'closed'; endingRequirements = '';
  }
  function canReplan(b) {
    return b.id && batches[batches.length - 1]?.id === b.id && b.end_ch === Math.max(0, ...chapters.map(ch => ch.num)) && b.chapters.every(ch => ch.status === 'pending');
  }
  function replan(b) {
    endingIntent = b.ending_intent || 'serial'; endingStyle = b.ending_style || 'closed'; endingRequirements = b.ending_requirements || '';
    replacingBatch = b; planningRequirements = b.synopsis; continuationCount = b.end_ch - b.start_ch + 1;
    document.getElementById('batch-planning')?.scrollIntoView({ behavior: 'smooth' });
  }


  onMount(refreshImportStatus);
  $: if (!$taskRunning) refreshImportStatus();

  let outlineFocusTried = false;
  $: if (!outlineFocusTried && chapters.length > 0) {
    outlineFocusTried = true;
    focusChapterFromSession();
  }

  async function focusChapterFromSession() {
    let raw;
    try { raw = sessionStorage.getItem(OUTLINE_FOCUS_KEY); } catch { return; }
    if (!raw) return;
    try { sessionStorage.removeItem(OUTLINE_FOCUS_KEY); } catch {}
    const num = parseInt(raw, 10);
    if (!num) return;
    const ch = chapters.find(c => c.num === num);
    if (!ch || !isOutlineEditable(ch) || $taskRunning) return;
    startEdit(ch);
    await tick();
    const el = document.querySelector(`[data-outline-chapter="${num}"]`);
    if (el) el.scrollIntoView({ block: 'center', behavior: 'smooth' });
  }

  async function refreshImportStatus() {
    try {
      const st = await api('GET', '/api/import/status');
      importStatus = st?.active ? st : null;
    } catch { importStatus = null; }
  }

  async function confirmOutline() {
    showConfirm($t('outline.toasts.confirmAsk'), async () => {
      try {
        await api('POST', '/api/outline/confirm');
        progress.set(await api('GET', '/api/progress'));
        addToast($t('outline.toasts.outlineConfirmed'), 'success');
        window.location.hash = '#writing';
      } catch (e) { addToast(e.message, 'error'); }
    });
  }

  async function reviseOutline() {
    const fb = reviseFeedback.trim();
    if (!fb) { addToast($t('outline.toasts.reviseFeedbackRequired'), 'error'); return; }
    try {
      await api('POST', '/api/outline/revise', { feedback: fb });
      addToast($t('outline.toasts.reviseStarted'), 'info');
      reviseFeedback = '';
      showRevise = false;
    } catch (e) { addToast(e.message, 'error'); }
  }

  async function deleteOutline() {
    showConfirm($t('outline.toasts.deleteConfirm', { n: chapters.length }), async () => {
      try {
        await api('DELETE', '/api/outline');
        progress.set(await api('GET', '/api/progress'));
        addToast($t('outline.toasts.deleted'), 'success');
      } catch (e) { addToast(e.message, 'error'); }
    });
  }

  async function generateContinuation() {
    if (!planningRequirements.trim() || !validCount || batchBlocked) return;
    if (endingIntent !== 'serial' && endingStyle === 'custom' && !endingRequirements.trim()) return;
    if (missingStorySetup.length && !setupSkipped) { setupPromptOpen = true; return; }
    const body = { chapter_count: Number(continuationCount), outline_synopsis: planningRequirements.trim(), long_term_direction: longTermDirection.trim(), mode: replacingBatch ? 'replace_last' : 'append', batch_id: replacingBatch?.id || 0 };
    Object.assign(body, { ending_intent: endingIntent, ending_style: endingIntent === 'serial' ? '' : endingStyle, ending_requirements: endingRequirements.trim() });
    const submitted = { revision: replacingBatch ? (replacingBatch.revision || 0) + 1 : 1, start: batchStart, end: batchStart + body.chapter_count - 1, synopsis: body.outline_synopsis };
    const run = async () => {
      try {
        await api('POST', '/api/outline/generate-continuation', body);
        submittedBatch = submitted;
        addToast($t('outline.toasts.continuationStarted'), 'info');
      } catch (e) { addToast(e.message, 'error'); }
    };
    if (replacingBatch) showConfirm($t('outline.batch.replaceConfirm'), run);
    else if (batches.some(b => b.planned_final)) showConfirm($t('ending.continueConfirm'), () => { body.confirm_continue = true; return run(); });
    else await run();
  }

  function openStorySetup() { window.location.hash = '#config'; }
  function continueWithoutStorySetup() { setupPromptOpen = false; setupSkipped = true; generateContinuation(); }

  function startEdit(ch) {
    if (checkingEdits || drafts[ch.num]) return;
    if (!Object.keys(drafts).length) draftVersion = p.outline_edit_version;
    drafts = { ...drafts, [ch.num]: {
      num: ch.num, title: ch.title, outline: ch.outline, cast: formatCharactersEdit(ch.characters),
    } };
  }

  function cancelEdit() {
    drafts = {};
    draftVersion = '';
    conflicts = [];
  }

  async function saveEdit() {
    const edits = Object.values(drafts).map(ch => ({
      num: ch.num, title: ch.title.trim(), outline: ch.outline.trim(), characters: parseCharactersEdit(ch.cast),
    }));
    if (edits.some(ch => !ch.title || !ch.outline)) { addToast($t('outline.toasts.editRequired'), 'error'); return; }
    checkingEdits = true;
    conflicts = [];
    try {
      const result = await api('PUT', '/api/outline/edits', { revision: draftVersion, edits });
      if (!result.saved) {
        conflicts = result.conflicts || [];
        await tick();
        document.getElementById('outline-edit-conflicts')?.focus();
        return;
      }
      progress.set(result.progress);
      addToast($t('outline.edit.saved'), 'success');
      cancelEdit();
    } catch (e) { addToast(e.message, 'error'); }
    finally { checkingEdits = false; }
  }

  async function previewImportSplit() {
    const content = importContent.trim();
    if (!content) { addToast($t('outline.toasts.importContentRequired'), 'error'); return; }
    try {
      const res = await api('POST', '/api/import/split', { content });
      importPreview = res.chapters || [];
    } catch (e) { addToast(e.message, 'error'); }
  }

  async function startImport() {
    try {
      await api('POST', '/api/import/start', { content: importContent.trim() });
      addToast($t('outline.toasts.importStarted'), 'info');
      showImport = false;
      importContent = '';
      importPreview = null;
    } catch (e) { addToast(e.message, 'error'); }
  }

  async function resumeImport() {
    try {
      await api('POST', '/api/import/resume');
      addToast($t('outline.toasts.importResumed'), 'info');
    } catch (e) { addToast(e.message, 'error'); }
  }

  async function confirmCharacterSuggestions() {
    const selected = $outlineCharacterSuggestions.filter(s => s._selected !== false);
    if (selected.length === 0) {
      addToast($t('outline.charSuggestions.noneSelected'), 'error');
      return;
    }
    try {
      await api('POST', '/api/outline/characters/confirm', { characters: selected });
      settings.set(await api('GET', '/api/settings'));
      outlineCharacterSuggestions.set([]);
      outlineCharacterShowSuggestions.set(false);
      addToast($t('outline.charSuggestions.adopted', { n: selected.length }), 'success');
    } catch (e) { addToast(e.message, 'error'); }
  }

  function entityAfter(suggestion) { return { ...(suggestion.before || {}), ...(suggestion.fields || {}) }; }
  let savingEntitySuggestions = false;
  async function decideStoryEntities(suggestions, decision) {
    if (savingEntitySuggestions || $taskRunning || suggestions.length === 0) return;
    savingEntitySuggestions = true;
    try {
      const decisions = suggestions.map(({ id }) => ({ id, decision }));
      progress.set(await api('POST', '/api/outline/entities/confirm', { decisions }));
      addToast($t(decision === 'accepted' ? 'outline.entities.accepted' : 'outline.entities.ignored'), 'success');
      settings.set(await api('GET', '/api/settings'));
    } catch (e) {
      addToast(e.message, 'error');
    } finally {
      savingEntitySuggestions = false;
    }
  }
  function pendingDependencies(suggestion) {
    const fields = suggestion.fields || {};
    const refs = [fields.source_id, fields.target_id, ...(fields.members || [])].filter(id => typeof id === 'string' && id.startsWith('candidate:'));
    return [...new Set(refs.map(id => id.slice('candidate:'.length)))].map(local => entitySuggestions.find(item => item.local_id === local)).filter(item => item && item.status !== 'accepted');
  }
  async function retryStoryEntities(batchID) {
    try { await api('POST', '/api/outline/entities/retry', { batch_id: batchID }); addToast($t('outline.entities.retryStarted'), 'info'); }
    catch (e) { addToast(e.message, 'error'); }
  }

  function dismissCharacterSuggestions() {
    outlineCharacterSuggestions.set([]);
    outlineCharacterShowSuggestions.set(false);
  }
  async function reviewStory() {
    try {
      await api("POST", "/api/story/review");
      addToast($t("outline.dynamic.reviewStarted"), "info");
    } catch (e) { addToast(e.message, "error"); }
  }
</script>

<div class="space-y-3">
  <StoryDataSummary />
  {#if entitySuggestionStatus === 'preparing' || failedEntityBatches.length || pendingEntitySuggestions.length}
    <section class="card bg-base-200 border border-primary/25">
      <div class="card-body p-4 gap-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div><h2 class="card-title text-base">{pendingEntitySuggestions.length ? $t('outline.entities.title', { n: pendingEntitySuggestions.length }) : $t('outline.entities.reviewTitle')}</h2><p class="text-sm text-base-content/65">{$t('outline.entities.hint')}</p></div>
          <div class="flex flex-wrap gap-2">
            {#each failedEntityBatches as batch (batch.id)}
              <button class="btn btn-outline btn-sm" on:click={() => retryStoryEntities(batch.id)} disabled={$taskRunning || savingEntitySuggestions}>{$t('outline.entities.retryBatch', { batch: batch.id })}</button>
            {/each}
            {#if pendingEntitySuggestions.length}
              <button class="btn btn-primary btn-sm" on:click={() => decideStoryEntities(pendingEntitySuggestions, 'accepted')} disabled={$taskRunning || savingEntitySuggestions} aria-busy={savingEntitySuggestions}>
                {$t('outline.entities.acceptAll')}
              </button>
            {/if}
          </div>
        </div>
        {#if entitySuggestionStatus === 'preparing'}
          <p class="text-sm text-base-content/65" role="status">{$t('outline.entities.preparing')}</p>
        {/if}
        {#if failedEntityBatches.length}<p class="alert alert-warning text-sm py-2">{$t(p?.outline_entity_error_key || 'outline.entities.failed')}</p>{/if}
        {#each pendingEntitySuggestions as suggestion (suggestion.id)}
          <article class="rounded-lg bg-base-300 p-3 space-y-2">
            <div class="flex flex-wrap items-center gap-2"><span class="badge badge-outline badge-sm">{$t(`storyHistory.kind.${suggestion.kind}`)}</span><span class="font-medium">{suggestion.fields?.name || suggestion.fields?.label || suggestion.entity_id || suggestion.local_id}</span><span class="text-xs text-base-content/65">{$t('outline.entities.chapter', { chapter: suggestion.source_chapter })}</span></div>
            <div class="grid md:grid-cols-2 gap-2 text-xs">
              <div><span class="text-base-content/60">{$t('storyHistory.before')}:</span><pre class="whitespace-pre-wrap break-words font-sans mt-1">{JSON.stringify(suggestion.before || {}, null, 2)}</pre></div>
              <div><span class="text-base-content/60">{$t('storyHistory.after')}:</span><pre class="whitespace-pre-wrap break-words font-sans mt-1">{JSON.stringify(entityAfter(suggestion), null, 2)}</pre></div>
            </div>
            <blockquote class="pl-3 border-l-2 border-primary/50 text-sm text-base-content/75">{suggestion.evidence}</blockquote>
            {#if pendingDependencies(suggestion).length}<p class="text-sm text-warning">{$t('outline.entities.dependencies', { names: pendingDependencies(suggestion).map(item => item.fields?.name || item.fields?.label || item.local_id).join('、') })}</p>{/if}
            <div class="flex justify-end gap-2">
              <button class="btn btn-ghost btn-sm" on:click={() => decideStoryEntities([suggestion], 'ignored')} disabled={$taskRunning || savingEntitySuggestions}>{$t('outline.entities.ignore')}</button>
              <button class="btn btn-primary btn-sm" on:click={() => decideStoryEntities([suggestion], 'accepted')} disabled={$taskRunning || savingEntitySuggestions || pendingDependencies(suggestion).length > 0}>{$t('outline.entities.accept')}</button>
            </div>
          </article>
        {/each}
      </div>
    </section>
  {/if}
  {#if setupPromptOpen}
    <section class="alert alert-warning items-start justify-between gap-4" role="status">
      <div class="min-w-0">
        <h2 class="font-semibold">{$t('outline.preflight.title')}</h2>
        <p class="text-sm mt-1">{$t('outline.preflight.hint')}</p>
        <ul class="list-disc ml-5 mt-2 text-sm">{#each missingStorySetup as key}<li>{$t(`outline.preflight.missing.${key}`)}</li>{/each}</ul>
      </div>
      <div class="flex flex-col sm:flex-row gap-2 shrink-0">
        <button class="btn btn-outline btn-sm" on:click={openStorySetup}>{$t('outline.preflight.openSettings')}</button>
        <button class="btn btn-primary btn-sm" on:click={continueWithoutStorySetup}>{$t('outline.preflight.continue')}</button>
      </div>
    </section>
  {/if}
  <div id="batch-planning" class="card bg-base-200">
    <div class="card-body p-4 gap-3">
      <h3 class="card-title text-base">{$t(batchActionKey)}</h3>
      <label class="block text-sm" for="batch-count">{$t('outline.batch.count')}</label>
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
        <input id="batch-count" type="number" min="1" max="36" step="1" class="input input-sm w-24" bind:value={continuationCount} disabled={batchBlocked} aria-describedby="batch-range" />
        <p id="batch-range" class="text-sm text-base-content/70" aria-live="polite">
          {#if validCount}
            {$t(replacingBatch
              ? (Number(continuationCount) === 1 ? 'outline.batch.regenerateSingle' : 'outline.batch.regenerateRange')
              : (Number(continuationCount) === 1 ? 'outline.batch.generateSingle' : 'outline.batch.generateRange'),
              { start: batchStart, end: batchStart + Number(continuationCount) - 1 })}
          {/if}
        </p>
      </div>
      <label class="block text-sm" for="batch-synopsis">{$t('outline.batch.synopsis')}</label>
      <textarea id="batch-synopsis" class="textarea w-full h-36" bind:value={planningRequirements} placeholder={$t('outline.batch.placeholder')} disabled={batchBlocked}></textarea>
      <label class="block text-sm" for="batch-direction">{$t('ending.direction')}</label>
      <p class="text-xs text-base-content/70">{$t('ending.directionHelp')}</p>
      <textarea id="batch-direction" class="textarea textarea-sm w-full h-20" bind:value={longTermDirection} placeholder={$t('ending.directionExample')} disabled={batchBlocked}></textarea>
      <label class="block text-sm" for="ending-intent">{$t('ending.intent')}</label>
      <select id="ending-intent" class="select select-sm w-full" bind:value={endingIntent} disabled={batchBlocked}>
        <option value="serial">{$t('ending.serial')}</option><option value="final">{$t('ending.final')}</option><option value="sequel">{$t('ending.sequel')}</option>
      </select>
      {#if endingIntent !== 'serial'}
        <label class="block text-sm" for="ending-style">{$t('ending.style')}</label>
        <select id="ending-style" class="select select-sm w-full" bind:value={endingStyle} disabled={batchBlocked}>
          <option value="closed">{$t('ending.closed')}</option><option value="open">{$t('ending.open')}</option><option value="custom">{$t('ending.custom')}</option>
        </select>
        <p class="text-xs text-base-content/70">{$t('ending.help')}</p>
        <label class="block text-sm" for="ending-requirements">{$t('ending.requirements')}</label>
        <textarea id="ending-requirements" class="textarea textarea-sm w-full" bind:value={endingRequirements} required={endingStyle === 'custom'} disabled={batchBlocked}></textarea>
      {/if}
      <div class="flex justify-end gap-2">
        {#if replacingBatch}<button class="btn btn-ghost btn-sm" disabled={$taskRunning} on:click={() => { replacingBatch = null; planningRequirements = ''; }}>{$t('common.cancel')}</button>{/if}
        <button class="btn btn-primary btn-sm" on:click={generateContinuation} disabled={batchBlocked || !validCount || !planningRequirements.trim() || (endingIntent !== 'serial' && endingStyle === 'custom' && !endingRequirements.trim())}>{$t(batchActionKey)}</button>
      </div>
    </div>
  </div>
  {#if !hasOutline}
    <!-- 空状态 -->
    <div class="text-center py-14 text-base-content/65">
      <div class="text-5xl mb-3"></div>
      <p class="text-base mb-1">{$t('outline.empty.title')}</p>
      <p class="text-sm text-base-content/65 mb-6">{$t('outline.empty.hint')}</p>
      <button class="btn btn-outline btn-sm" on:click={() => showImport = !showImport} disabled={$taskRunning}>{$t('outline.btn.import')}</button>
    </div>

    {#if showImport}
      <div class="card bg-base-200">
        <div class="card-body p-4 gap-2">
          <h3 class="card-title text-base">{$t('outline.import.title')}</h3>
          <p class="text-xs text-base-content/65">{$t('outline.import.hint')}</p>
          <textarea class="textarea w-full h-48 text-sm font-serif" bind:value={importContent} on:input={() => importPreview = null} placeholder={$t('outline.import.placeholder')} disabled={$taskRunning}></textarea>
          <div class="flex justify-end gap-2">
            <button class="btn btn-ghost btn-xs" on:click={() => { showImport = false; importContent = ''; importPreview = null; }}>{$t('common.cancel')}</button>
            <button class="btn btn-primary btn-xs" on:click={previewImportSplit} disabled={$taskRunning || !importContent.trim()}>{$t('outline.import.preview')}</button>
          </div>

          {#if importPreview}
            <div class="bg-base-300 rounded-lg p-3 space-y-2">
              <div class="text-sm font-medium">{$t('outline.import.previewTitle', { n: importPreview.length })}</div>
              <div class="max-h-64 overflow-y-auto space-y-1">
                {#each importPreview as ch (ch.num)}
                  <div class="bg-base-100/50 rounded p-2 text-xs flex items-baseline gap-2">
                    <span class="font-bold text-base-content/65 w-8 shrink-0">{ch.num}</span>
                    <span class="font-medium shrink-0">{ch.title}</span>
                    <span class="text-base-content/65 shrink-0">{$t('outline.import.words', { n: ch.word_count })}</span>
                    <span class="text-base-content/65 truncate">{ch.preview}</span>
                  </div>
                {/each}
              </div>
              <p class="text-xs text-base-content/65">{$t('outline.import.startHint')}</p>
              <div class="flex justify-end">
                <button class="btn btn-success btn-xs" on:click={startImport} disabled={$taskRunning || importPreview.length === 0}>{$t('outline.import.start')}</button>
              </div>
            </div>
          {/if}
        </div>
      </div>
    {/if}
  {:else}
    {#if importStatus}
      <div class="alert alert-warning py-2 text-sm flex items-center justify-between">
        <span>{$t('outline.import.resumeBanner', { done: importStatus.cursor, total: importStatus.total })}</span>
        <button class="btn btn-primary btn-xs" on:click={resumeImport} disabled={$taskRunning}>{$t('outline.import.resume')}</button>
      </div>
    {/if}
    {#if editCount}
      <div class="card bg-base-200 p-4 space-y-3">
        <div class="flex flex-wrap items-center gap-2">
          <p class="grow text-sm">{$t('outline.edit.drafts', { n: editCount })}</p>
          <button class="btn btn-ghost btn-sm" on:click={cancelEdit} disabled={checkingEdits}>{$t('outline.edit.discard')}</button>
          <button class="btn btn-primary btn-sm" on:click={saveEdit} disabled={checkingEdits || $taskRunning}>{$t(checkingEdits ? 'outline.edit.checking' : 'outline.edit.save')}</button>
        </div>
        {#if conflicts.length}
          <div id="outline-edit-conflicts" tabindex="-1" role="alert" class="space-y-2">
            <h3 class="font-semibold">{$t('outline.edit.conflicts')}</h3>
            {#each conflicts as c}
              <div class="rounded border border-error/40 p-2 text-sm">
                <p>{$t('outline.edit.conflictChapters', { a: c.chapter, b: c.other_chapter })} · {c.reason}</p>
                <blockquote>{c.quote}</blockquote>
                <blockquote>{c.other_quote}</blockquote>
              </div>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
    <ConfigChangePanel />

    {#if $outlineCharacterShowSuggestions && $outlineCharacterSuggestions.length > 0}
      <div class="card bg-base-200 border border-primary/30 ">
        <div class="card-body py-4 gap-3">
          <h3 class="font-semibold">{$t('outline.charSuggestions.title', { n: $outlineCharacterSuggestions.length })}</h3>
          <p class="text-sm text-base-content/60">{$t('outline.charSuggestions.hint')}</p>
          <div class="space-y-2 max-h-72 overflow-y-auto">
            {#each $outlineCharacterSuggestions as s}
              <label class="flex gap-3 p-3 rounded-lg bg-base-300/50 cursor-pointer">
                <input type="checkbox" class="checkbox checkbox-sm mt-1" bind:checked={s._selected} />
                <div class="min-w-0 flex-1">
                  <div class="font-medium">{s.name}</div>
                  {#if s.description}
                    <div class="text-sm text-base-content/70 mt-1">{s.description}</div>
                  {/if}
                  <div class="text-xs text-base-content/65 mt-1">
                    {$t('outline.charSuggestions.line', { chapter: s.chapter_num, role: s.role || $t('outline.charSuggestions.noRole') })}
                  </div>
                </div>
              </label>
            {/each}
          </div>
          <div class="flex gap-2">
            <button class="btn btn-primary btn-sm" disabled={$taskRunning} on:click={confirmCharacterSuggestions}>{$t('outline.charSuggestions.adopt')}</button>
            <button class="btn btn-ghost btn-sm" on:click={dismissCharacterSuggestions}>{$t('outline.charSuggestions.dismiss')}</button>
          </div>
        </div>
      </div>
    {/if}

    <!-- 操作栏 -->
    <div class="card bg-base-200">
      <div class="card-body p-4 gap-2">
        <div class="flex items-center gap-2 flex-wrap">
          <h3 class="text-base font-semibold flex-1 min-w-0 truncate">{displayTitle || $t('common.untitled')}</h3>
          {#if inOutlinePhase}
            <button class="btn btn-success btn-xs" on:click={confirmOutline} disabled={$taskRunning || chapters.length === 0}>{$t('outline.btn.confirm')}</button>
          {/if}
          <button class="btn btn-outline btn-xs" on:click={reviewStory} disabled={$taskRunning || !hasAccepted}>{$t('outline.dynamic.review')}</button>
          <button class="btn btn-outline btn-xs" on:click={() => showRevise = !showRevise} disabled={$taskRunning}>{$t('outline.btn.revise')}</button>
          {#if !hasAccepted}
            <button class="btn btn-error btn-outline btn-xs" on:click={deleteOutline} disabled={$taskRunning}>{$t('outline.btn.deleteOutline')}</button>
          {/if}
        </div>

        {#if showRevise}
          <div class="bg-base-300 rounded-lg p-3 space-y-2">
            <textarea class="textarea textarea-sm w-full h-20 text-sm" bind:value={reviseFeedback} placeholder={$t('outline.revise.placeholder')} disabled={$taskRunning}></textarea>
            <div class="flex justify-between items-center">
              <span class="text-xs text-base-content/65">{$t('outline.revise.hint')}</span>
              <div class="flex gap-2">
                <button class="btn btn-ghost btn-xs" on:click={() => { showRevise = false; reviseFeedback = ''; }}>{$t('common.cancel')}</button>
                <button class="btn btn-primary btn-xs" on:click={reviseOutline} disabled={$taskRunning || !reviseFeedback.trim()}>{$t('outline.revise.submit')}</button>
              </div>
            </div>
          </div>
        {/if}

		{#if p.latest_planning_review}
			<div class="bg-secondary/10 border border-secondary/30 rounded p-3 text-sm whitespace-pre-wrap">{p.latest_planning_review.content}</div>
		{/if}

        {#if p.core_prompt}
          <div>
            <span class="text-xs text-base-content/65">{$t('outline.corePrompt')}</span>
            <div class="bg-base-300 rounded p-2 text-sm mt-0.5 max-h-24 overflow-y-auto">{p.core_prompt}</div>
          </div>
        {/if}

      </div>
    </div>

    <!-- 章节大纲列表 -->
    <div class="card bg-base-200">
      <div class="card-body p-4 gap-2">
        <div class="flex items-center justify-between">
          <h4 class="text-sm font-semibold text-base-content/60">{$t('outline.chapterList')} <span class="font-normal text-base-content/65">{$t('outline.chapterList.summary', { total: projectChapterCount, suffix: pendingCount ? $t('outline.chapterList.pendingSuffix', { n: pendingCount }) : '' })}</span></h4>
          <span class="text-xs text-base-content/65">{$t('outline.chapterList.editHint')}</span>
        </div>
        <div class="space-y-1.5">
          {#each groups as group (group.id)}
            <section class="border border-base-content/10 rounded-lg p-3 space-y-2">
              <div class="flex items-center justify-between gap-2">
                <h4 class="font-semibold text-sm">{group.id ? $t('outline.batch.range', { start: group.start_ch, end: group.end_ch }) : $t('outline.batch.imported')}</h4>
                {#if group.planned_final}<span class="badge badge-info">{$t('ending.marker', {num: group.end_ch})}</span>{/if}
                {#if canReplan(group)}<button class="btn btn-outline btn-xs" disabled={batchBlocked} on:click={() => replan(group)}>{$t('outline.batch.replan')}</button>{/if}
              </div>
              {#if group.synopsis}<p class="whitespace-pre-wrap text-sm text-base-content/70 mb-3">{group.synopsis}</p>{/if}
          {#each group.chapters as ch (ch.num)}
            {#if drafts[ch.num]}
              <div data-outline-chapter={ch.num} class="bg-base-300 rounded-lg p-3 space-y-2 ring-1 ring-primary/50">
                <div class="flex items-center gap-2">
                  <span class="text-sm font-bold text-base-content/65 shrink-0">{$t('outline.chapter.chapterLabel', { num: ch.num })}</span>
                  <input type="text" class="input input-sm flex-1" bind:value={drafts[ch.num].title} placeholder={$t('outline.chapter.titlePlaceholder')} disabled={$taskRunning || checkingEdits} />
                </div>
                <textarea class="textarea textarea-sm w-full h-24 text-sm" bind:value={drafts[ch.num].outline} placeholder={$t('outline.chapter.outlinePlaceholder')} disabled={$taskRunning || checkingEdits}></textarea>
                <div>
                  <label for={`chapter-cast-${ch.num}`} class="text-xs text-base-content/65 mb-1 block">{$t('outline.chapter.castLabel')}</label>
                  <textarea id={`chapter-cast-${ch.num}`} class="textarea textarea-sm w-full h-16 text-sm font-mono" bind:value={drafts[ch.num].cast} placeholder={$t('outline.chapter.castPlaceholder')} disabled={$taskRunning || checkingEdits}></textarea>
                  <p class="text-xs text-base-content/65 mt-0.5">{$t('outline.chapter.castHint')}</p>
                </div>
              </div>
            {:else}
              <!-- svelte-ignore a11y-click-events-have-key-events -->
              <!-- svelte-ignore a11y-no-static-element-interactions -->
              <div
                data-outline-chapter={ch.num}
                class="bg-base-300 rounded-lg p-2.5 group {isOutlineEditable(ch) && !$taskRunning ? 'cursor-pointer hover:ring-1 hover:ring-primary/40' : ''}"
                on:click={() => isOutlineEditable(ch) && !$taskRunning && startEdit(ch)}
              >
                <div class="flex items-center gap-2">
                  <span class="text-sm font-bold text-base-content/65 w-12 shrink-0">{ch.num}</span>
                  <span class="text-sm font-medium flex-1 min-w-0 truncate">{ch.title}</span>
                  <span class="badge badge-xs {statusMeta[ch.status]?.cls || 'badge-ghost'}">{statusMeta[ch.status]?.label || ch.status}</span>
                  {#if isOutlineEditable(ch)}
                    <span class="text-xs text-primary opacity-0 group-hover:opacity-100 transition-opacity shrink-0">{$t('outline.chapter.editTag')}</span>
                  {/if}
                </div>
                {#if ch.characters?.length}
                  <div class="flex flex-wrap gap-1 mt-1.5 ml-14">
                    {#each ch.characters as c}
                      <span class="badge badge-ghost badge-xs gap-0.5" title={c.note || ''}>
                        {c.name}{#if c.first_appearance}<span class="text-warning">*</span>{/if}
                      </span>
                    {/each}
                  </div>
                {/if}
                <p class="text-xs text-base-content/65 mt-1 ml-14 line-clamp-2">{ch.outline}</p>
              </div>
            {/if}
          {/each}
            </section>
          {/each}
        </div>

        {#if $streamingChapterIdx >= 0 && $streamingContent}
          <div class="bg-base-300 rounded p-3 mt-1 text-sm max-h-48 overflow-y-auto chapter-content">
            <div class="text-xs text-base-content/65 mb-1 flex items-center gap-1">
              <span class="loading loading-dots loading-xs"></span> {$t('outline.streamHint')}
            </div>
            {$streamingContent}
          </div>
        {/if}
      </div>
    </div>
  {/if}
</div>
