<script>
  import { onDestroy } from 'svelte';
  import { tweened } from 'svelte/motion';
  import { currentTaskName, logEntries, taskActivity, taskRunning, taskTokenUsage } from '../lib/stores.js';
  import { t, uiLocale } from '../lib/i18n/index.js';
  import { TOKEN_POLL_INTERVAL_MS } from '../lib/tokenPoll.js';

  let showLogs = false;
  $: taskLogs = $logEntries.slice(-20);
  $: numberFormat = new Intl.NumberFormat($uiLocale, { maximumFractionDigits: 0 });

  const zeroTokens = { prompt_tokens: 0, completion_tokens: 0 };
  const displayedTokens = tweened(zeroTokens);
  let targetTokens = zeroTokens;
  const motionPreference = window.matchMedia('(prefers-reduced-motion: reduce)');
  const unsubscribeTokens = taskTokenUsage.subscribe(usage => {
    if (usage && usage.prompt_tokens === targetTokens.prompt_tokens &&
        usage.completion_tokens === targetTokens.completion_tokens) return;
    targetTokens = usage ?? zeroTokens;
    displayedTokens.set(targetTokens, {
      duration: usage && !motionPreference.matches ? TOKEN_POLL_INTERVAL_MS : 0,
    });
  });
  function syncMotionPreference() {
    if (motionPreference.matches) displayedTokens.set(targetTokens, { duration: 0 });
  }
  motionPreference.addEventListener('change', syncMotionPreference);

  let now = Date.now(), timer = null;
  $: if ($taskRunning && !timer) timer = setInterval(() => now = Date.now(), 1000);
  $: if (!$taskRunning && timer) { clearInterval(timer); timer = null; }
  $: phase = $taskActivity?.phase || 'preparing';
  $: phaseStart = Date.parse($taskActivity?.phase_started_at || '') || now;
  $: elapsed = Math.max(0, Math.floor((now - phaseStart) / 1000));
  $: retryRemaining = Math.max(0, ($taskActivity?.retry_seconds || 0) - elapsed);
  $: phaseText = phase === 'retry_wait'
    ? $t('task.phase.retry_wait', { seconds: retryRemaining })
    : $t(`task.phase.${phase}`);
  $: announcement = phase === 'retry_wait' ? $t('task.phase.retry_wait.announce') : $t(`task.phase.${phase}.announce`);

  function formatTime(seconds) {
    const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60), s = seconds % 60;
    return h ? `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}` : `${m}:${String(s).padStart(2, '0')}`;
  }
  onDestroy(() => {
    clearInterval(timer);
    unsubscribeTokens();
    motionPreference.removeEventListener('change', syncMotionPreference);
    displayedTokens.set(zeroTokens, { duration: 0 });
  });
</script>

{#if $taskRunning || taskLogs.length > 0}
  <section class="shrink-0 border-b border-base-content/10 bg-base-200" aria-label={$t('task.activity.label')}>
    <div class="flex flex-wrap items-center gap-x-5 gap-y-2 px-3 py-2 sm:px-5">
      {#if $taskRunning}
        <span class="sr-only" role="status" aria-live="polite">{$currentTaskName || $t('app.aiThinking')} · {announcement}</span>
        <div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span class="font-semibold">{$currentTaskName || $t('app.aiThinking')}</span>
          <span class="rounded bg-primary/10 px-2 py-0.5 font-semibold text-base-content">{phaseText}</span>
          <span class="tabular-nums text-base-content/75">{$t('task.activity.elapsed', { time: formatTime(elapsed) })}</span>
        </div>
        {#if $taskTokenUsage}
          <dl class="flex flex-wrap gap-x-4 gap-y-1 text-sm" aria-label={$t('task.tokens.label')}>
            <div class="flex items-baseline gap-2">
              <dt class="text-base-content/75">{$t('task.tokens.input')}</dt>
              <dd class="font-semibold tabular-nums">{numberFormat.format($displayedTokens.prompt_tokens)}</dd>
            </div>
            <div class="flex items-baseline gap-2">
              <dt class="text-base-content/75">{$t('task.tokens.output')}</dt>
              <dd class="font-semibold tabular-nums">{numberFormat.format($displayedTokens.completion_tokens)}</dd>
            </div>
          </dl>
        {/if}
      {/if}
      {#if taskLogs.length > 0}
        <button class="btn btn-ghost btn-sm ml-auto" aria-controls="task-activity-logs" aria-expanded={showLogs} on:click={() => showLogs = !showLogs}>
          {$t('task.activity.logs')}
        </button>
      {/if}
    </div>
    <div id="task-activity-logs" hidden={!showLogs} class="max-h-36 overflow-y-auto border-t border-base-content/10 px-3 py-2 text-sm sm:px-5">
      {#each taskLogs as entry}
        <div class="flex gap-3 py-0.5">
          <span class="shrink-0 tabular-nums text-base-content/65">{entry.time}</span>
          <span class="min-w-0 break-words {entry.level === 'error' ? 'text-error' : entry.level === 'warn' ? 'text-warning' : ''}">{entry.msg}</span>
        </div>
      {/each}
    </div>
  </section>
{/if}
