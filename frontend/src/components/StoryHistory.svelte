<script>
  import { api } from '../lib/api.js';
  import { addToast, settings } from '../lib/stores.js';
  import { t } from '../lib/i18n/index.js';

  let changes = [], chapter = '', loading = false, request = 0;
  async function load() {
    loading = true;
    const id = ++request;
    try {
      const query = chapter.trim() ? `?chapter=${encodeURIComponent(chapter.trim())}` : '';
      const next = await api('GET', '/api/settings/story-history' + query);
      if (id === request) changes = next;
    } catch (e) { if (id === request) addToast(e.message, 'error'); }
    finally { if (id === request) loading = false; }
  }
  $: if ($settings) load();
  const value = v => v == null ? '—' : typeof v === 'string' ? v : JSON.stringify(v);
  const label = (key, fallback) => $t(key) === key ? fallback : $t(key);
</script>

<section class="card bg-base-200">
  <div class="card-body p-4 gap-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div><h2 class="card-title text-base">{$t('storyHistory.title')}</h2><p class="text-sm text-base-content/65">{$t('storyHistory.hint')}</p></div>
      <div class="flex gap-2 items-center">
        <label class="sr-only" for="story-history-chapter">{$t('storyHistory.chapter')}</label>
        <input id="story-history-chapter" class="input input-sm w-28" type="number" min="1" bind:value={chapter} placeholder={$t('storyHistory.allChapters')} on:keydown={e => e.key === 'Enter' && load()} />
        <button class="btn btn-outline btn-sm" on:click={load} disabled={loading}>{loading ? $t('common.loading') : $t('storyHistory.filter')}</button>
      </div>
    </div>
    {#if changes.length === 0}
      <p class="text-sm text-base-content/60 py-2">{$t(loading ? 'common.loading' : 'storyHistory.empty')}</p>
    {:else}
      <ol class="divide-y divide-base-content/10">
        {#each changes as change (change.id)}
          <li class="py-3 first:pt-0 last:pb-0">
            <div class="flex flex-wrap items-center gap-2">
              <span class="badge badge-sm {change.status === 'applied' ? 'badge-success' : change.status === 'pending' ? 'badge-warning' : 'badge-ghost'}">{label(`storyHistory.status.${change.status}`, change.status)}</span>
              <span class="text-sm font-medium">{label(`storyHistory.kind.${change.kind}`, change.kind)} · {change.entity_id}</span>
              <span class="text-xs text-base-content/65">{$t(change.source_kind === 'outline' ? 'storyHistory.sourceOutline' : 'storyHistory.sourceChapter', { chapter: change.source?.chapter || change.source_chapter })}</span>
              {#if change.source_stale}<span class="badge badge-warning badge-sm">{$t('storyHistory.sourceStale')}</span>{/if}
            </div>
            {#if change.reason}<p class="text-xs text-warning mt-1">{label(`storyHistory.reason.${change.reason}`, change.reason)}</p>{/if}
            <div class="grid md:grid-cols-2 gap-2 mt-2 text-xs">
              <p class="min-w-0 break-words"><span class="text-base-content/60">{$t('storyHistory.before')}:</span> {value(change.before)}</p>
              <p class="min-w-0 break-words"><span class="text-base-content/60">{$t('storyHistory.after')}:</span> {value(change.after)}</p>
            </div>
            {#if change.source?.quote}<blockquote class="mt-2 pl-3 border-l-2 border-primary/50 text-xs text-base-content/70 line-clamp-3">{change.source.quote}</blockquote>{/if}
          </li>
        {/each}
      </ol>
    {/if}
  </div>
</section>
