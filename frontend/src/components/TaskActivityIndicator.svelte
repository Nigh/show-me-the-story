<script>
  import { onDestroy } from 'svelte';
  import { currentTaskName, taskActivity, taskRunning } from '../lib/stores.js';
  import TaskTokenBadge from './TaskTokenBadge.svelte';
  import { t } from '../lib/i18n/index.js';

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
  onDestroy(() => clearInterval(timer));
</script>

{#if $taskRunning}
  <div class="flex min-w-0 items-center gap-2 rounded-lg border border-warning/30 bg-warning/10 px-3 py-2" role="group" aria-label={$t('task.activity.label')}>
    <span class="loading loading-spinner loading-sm text-warning shrink-0" aria-hidden="true"></span>
    <div class="min-w-0 flex flex-wrap items-center gap-x-2 gap-y-0.5">
      <span class="sr-only" role="status" aria-live="polite">{$currentTaskName || $t('app.aiThinking')} · {announcement}</span>
      <span class="text-sm font-medium">{$currentTaskName || $t('app.aiThinking')}</span>
      <span class="text-sm text-base-content/75">{phaseText}</span>
      <span class="text-xs text-base-content/65">{$t('task.activity.elapsed', { time: formatTime(elapsed) })}</span>
      <TaskTokenBadge className="text-xs text-base-content/65 font-mono" />
    </div>
  </div>
{/if}
