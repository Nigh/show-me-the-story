<script>
  import { settings } from '../lib/stores.js';
  import { api } from '../lib/api.js';
  import { t } from '../lib/i18n/index.js';

  export let compact = false;
  let history = [], request = 0;
  $: if ($settings) loadHistory();
  async function loadHistory() {
    const id = ++request;
    try { const next = await api('GET', '/api/settings/story-history'); if (id === request) history = next; } catch { if (id === request) history = []; }
  }
  $: counts = [
    ['config.char.title', $settings?.characters?.length || 0],
    ['config.wv.title', $settings?.worldview?.length || 0],
    ['config.org.title', $settings?.organizations?.length || 0],
    ['config.rel.title', $settings?.relations?.length || 0],
  ];
  $: pending = history.filter(change => change.status === 'pending').length;
  function openStoryData() { window.location.hash = '#story-data'; }
</script>

<section class="rounded-lg border border-base-content/10 bg-base-200 {compact ? 'p-3' : 'p-4'}">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="min-w-0">
      <h2 class="font-medium">{$t('outline.context.title')}</h2>
      <div class="flex flex-wrap gap-1.5 mt-2">{#each counts as [label, count]}<span class="badge badge-ghost badge-sm">{$t(label)} · {count}</span>{/each}</div>
      <p class="text-xs text-base-content/65 mt-2" role="status">{pending ? $t('storyData.pending', { n: pending }) : $t('storyData.noPending')}</p>
    </div>
    <button class="btn btn-outline btn-sm shrink-0" on:click={openStoryData}>{$t('outline.context.open')}</button>
  </div>
</section>
