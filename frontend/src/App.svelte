<script>
  import { currentPage } from './lib/router.js';
  import { progress, taskRunning, contextPage, toastStore, currentProject, projectLanguage, config, settings, chatSessions, currentChatSession } from './lib/stores.js';
  import { connectSSE } from './lib/sse.js';
  import { api } from './lib/api.js';
  import { onMount, onDestroy } from 'svelte';
  import { t, uiLocale, setLocale } from './lib/i18n/index.js';
  import TaskActivityIndicator from './components/TaskActivityIndicator.svelte';
  import Projects from './pages/Projects.svelte';
  import Config from './pages/Config.svelte';
  import ApiSettings from './pages/ApiSettings.svelte';
  import Outline from './pages/Outline.svelte';
  import Writing from './pages/Writing.svelte';
  import Proofread from './pages/Proofread.svelte';
  import Skills from './pages/Skills.svelte';
  import Foreshadows from './pages/Foreshadows.svelte';
  import Memory from './pages/Memory.svelte';
  import ChatPanel from './components/ChatPanel.svelte';
  import ConfirmModal from './components/ConfirmModal.svelte';
  import StorageErrorModal from './components/StorageErrorModal.svelte';

  let chatPanel;
  let initializing = true;
  let restoring = false;
  let restoreTimer;
  let destroyed = false;
  let assistantOpen = false;
  let assistantButton;

  $: if ($taskRunning && !$currentProject) restoreCurrentProject();

  onDestroy(() => { destroyed = true; clearTimeout(restoreTimer); });

  async function restoreCurrentProject() {
    if (restoring || destroyed) return;
    restoring = true;
    try {
      const cur = await api('GET', '/api/projects/current');
      if (destroyed) return;
      if (cur.name && cur.name !== $currentProject) {
        config.set(null);
        progress.set(null);
        settings.set(null);
        chatSessions.set([]);
        currentChatSession.set(null);
        currentProject.set(cur.name);
        initializing = false;
        if (cur.language) {
          projectLanguage.set(cur.language);
          setLocale(cur.language);
        }
        if ($taskRunning) currentPage.set('writing');
        await Promise.allSettled([
          api('GET', '/api/config').then(config.set),
          api('GET', '/api/progress').then(progress.set),
          api('GET', '/api/settings').then(settings.set),
          api('GET', '/api/chat/sessions').then(chatSessions.set),
        ]);
      }
      initializing = false;
    } catch (_) {
      clearTimeout(restoreTimer);
      if (!destroyed) restoreTimer = setTimeout(restoreCurrentProject, 2000);
    } finally {
      restoring = false;
    }
  }

  let appVersion = '';
  let latestVersion = '';
  let hasUpdate = false;
  const latestReleaseURL = 'https://github.com/Nigh/show-me-the-story/releases/latest';

  $: $contextPage = $currentPage;
  $: if ($currentProject && $currentPage === 'projects') goTo('config');

  onMount(async () => {
    restoreCurrentProject();
    connectSSE();
    // Fetch app version
    try {
      const ver = await api('GET', '/api/version');
      appVersion = ver.version || 'dev';
    } catch (e) {}
    // Check for updates (skip for dev builds)
    if (appVersion && appVersion !== 'dev') {
      try {
        const resp = await fetch('https://api.github.com/repos/Nigh/show-me-the-story/releases/latest');
        if (resp.ok) {
          const data = await resp.json();
          latestVersion = data.tag_name || '';
          if (latestVersion && latestVersion !== appVersion) {
            hasUpdate = true;
          }
        }
      } catch (e) {}
    }
  });

  $: phase = $progress
    ? ($progress.phase === 'outline' ? $t('app.phase.outline')
        : $progress.phase === 'writing' ? $t('app.phase.writing')
        : $progress.phase)
    : $t('app.phase.unstarted');
  $: chapterStats = (() => {
    const chs = ($progress?.chapters || []).filter(c => !c.inherited);
    const accepted = chs.filter(c => c.status === 'accepted').length;
    return $t('app.chapters.count', { accepted, total: chs.length });
  })();

  async function sendToChat(text) {
    if (chatPanel) await chatPanel.sendMessageToChat(text);
  }

  async function backToProjects() {
    if ($taskRunning || restoring) return;
    try {
      const status = await api('GET', '/api/status');
      if (status.is_task_running || $taskRunning) {
        taskRunning.set(true);
        return;
      }
    } catch (_) { return; }
    closeAssistant();
    currentProject.set(null);
    config.set(null);
  }

  async function openProjectPicker() {
    if ($currentProject) await backToProjects();
    if (!$currentProject && $currentPage === 'api-settings') goTo('config');
  }

  function toggleLocale() {
    setLocale($uiLocale === 'en' ? 'zh' : 'en');
  }

  function openAssistant() {
    assistantOpen = true;
    requestAnimationFrame(() => document.querySelector('#writing-assistant button')?.focus());
  }
  function closeAssistant() {
    if (!assistantOpen) return;
    assistantOpen = false;
    requestAnimationFrame(() => assistantButton?.focus());
  }
  function goTo(page) {
    window.location.hash = '#' + page;
    if (page === 'api-settings') closeAssistant();
  }
  function handleShellKeydown(event) {
    if (event.key === 'Escape') { closeAssistant(); return; }
    if (event.key !== 'Tab' || !assistantOpen) return;
    const panel = document.getElementById('writing-assistant');
    if (!panel) return;
    const controls = [...panel.querySelectorAll('button:not(:disabled), [href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])')];
    if (!controls.length) return;
    const first = controls[0], last = controls[controls.length - 1];
    if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
    else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
  }
</script>

<svelte:head>
  <title>{$t('app.title')}</title>
</svelte:head>

<svelte:window on:keydown={handleShellKeydown} />

<div class="app-shell flex bg-base-300 text-base-content overflow-hidden">
  <nav id="workspace-navigation" class="app-navigation flex flex-col shrink-0 bg-base-200 border-r border-base-content/10 px-2 py-3 sm:px-3" aria-label={$t('app.navigation')}>
    <div class="mb-3 px-1 sm:px-2">
      <p class="app-brand text-sm font-semibold leading-tight sm:text-base">{$t('app.title')}</p>
      <div class="mt-1 flex flex-wrap items-center gap-1.5">
        {#if appVersion}<span class="font-mono text-xs text-base-content/70">{appVersion}</span>{/if}
        {#if hasUpdate}
          <a href={latestReleaseURL} target="_blank" rel="noopener" class="link link-primary text-xs">{$t('app.newVersion')}</a>
        {/if}
      </div>
    </div>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <button
        class="nav-item btn btn-outline btn-sm mb-2 w-full justify-start text-left"
        on:click={openProjectPicker}
        disabled={$taskRunning || restoring}
        aria-current={!$currentProject && $currentPage !== 'api-settings' ? 'page' : undefined}
        title={$taskRunning ? $t('app.switchProject.disabled') : $currentProject ? $t('app.switchProject.tooltip') : $t('projects.title')}
      >
        {$t('app.switchProject')}
      </button>
      {#each [
        ['nav.group.creation', [['config', 'nav.config'], ['outline', 'nav.outline'], ['writing', 'nav.writing'], ['proofread', 'nav.proofread']]],
        ['nav.group.story', [['story-data', 'nav.storyData'], ['foreshadows', 'nav.foreshadows'], ['memory', 'nav.memory']]],
        ['nav.group.tools', [['skills', 'nav.skills']]],
      ] as [group, items]}
        <div class="nav-divider" aria-hidden="true"></div>
        <div class="px-2 py-1 text-xs font-medium text-base-content/65">{$t(group)}</div>
        {#each items as [page, labelKey]}
          {@const selected = $currentProject && ($currentPage === page || (page === 'story-data' && $currentPage === 'relations'))}
          <button
            class="nav-item btn btn-sm w-full justify-start text-left {selected ? 'btn-primary font-medium' : 'btn-ghost'}"
            aria-current={selected ? 'page' : undefined}
            disabled={!$currentProject}
            on:click={() => goTo(page)}
          >
            {$t(labelKey)}
          </button>
        {/each}
      {/each}
    </div>

    <div class="mt-2 grid shrink-0 gap-1 border-t border-base-content/10 pt-2">
      {#if $currentProject && $currentPage !== 'api-settings'}
        <button bind:this={assistantButton} class="nav-item btn btn-ghost btn-sm justify-start text-left xl:hidden" on:click={openAssistant} aria-expanded={assistantOpen} aria-controls="writing-assistant">{$t('app.assistant')}</button>
      {/if}
      <button class="nav-item btn btn-outline btn-sm justify-start text-left {$currentPage === 'api-settings' ? 'btn-primary' : ''}" aria-current={$currentPage === 'api-settings' ? 'page' : undefined} on:click={() => goTo('api-settings')}>{$t('nav.apiSettings')}</button>
      <button class="nav-item btn btn-ghost btn-sm justify-start text-left" on:click={toggleLocale} aria-label={$t('app.uiLang.switch')} title={$t('app.uiLang.switch')}>
        <svg class="size-5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="m5 8 6 6M4 14l6-6 2-3M2 5h12M7 2h1m5 19 4-10 4 10m-6.5-4h5"/>
        </svg>
        <span lang={$uiLocale === 'en' ? 'zh' : 'en'}>{$uiLocale === 'en' ? '中文' : 'English'}</span>
      </button>
    </div>
  </nav>

  <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
    {#if $currentProject}
      <header class="app-header flex min-h-14 shrink-0 flex-wrap items-center justify-start gap-x-2 gap-y-1 border-b border-base-content/10 bg-base-200 px-3 sm:px-5">
        <span class="app-project-title min-w-0 text-base font-semibold leading-snug">「{$config?.story?.title?.trim() || $t('app.untitled')}」</span>
        <span class="badge badge-sm badge-outline uppercase" title={$projectLanguage === 'en' ? 'English' : '中文'}>
          {$projectLanguage === 'en' ? 'EN' : 'ZH'}
        </span>
        <span class="badge badge-sm" class:badge-primary={$progress}>{phase}</span>
        <span class="badge badge-sm badge-ghost">{chapterStats}</span>
      </header>
    {/if}
    <TaskActivityIndicator />

    {#if initializing || ($taskRunning && !$currentProject)}
      <main class="flex flex-1 items-center justify-center" aria-busy="true">
        <span class="loading loading-spinner loading-lg"></span>
      </main>
    {:else if !$currentProject && $currentPage === 'api-settings'}
      <main class="project-picker @container min-w-0 flex-1 overflow-y-auto p-3 sm:p-8"><ApiSettings /></main>
    {:else if !$currentProject}
      <main class="project-picker @container min-w-0 flex-1 overflow-y-auto p-3 sm:p-8"><Projects /></main>
    {:else}
      <div class="workspace flex flex-1 overflow-hidden">
        {#if assistantOpen}
          <button class="workspace-scrim" aria-label={$t('common.close')} on:click={closeAssistant}></button>
        {/if}

        <!-- Center: page content -->
        <main class="workspace-main @container flex-[2] min-w-0 overflow-y-auto p-3 sm:p-5 xl:border-r xl:border-base-content/10">
          {#if $currentPage === 'config'}
            <Config {sendToChat} />
          {:else if $currentPage === 'story-data' || $currentPage === 'relations'}
            <Config mode="story-data" focusRelations={$currentPage === 'relations'} />
          {:else if $currentPage === 'api-settings'}
            <ApiSettings />
          {:else if $currentPage === 'outline'}
            <Outline />
          {:else if $currentPage === 'writing'}
            <Writing />
          {:else if $currentPage === 'proofread'}
            <Proofread />
          {:else if $currentPage === 'foreshadows'}
            <Foreshadows />
          {:else if $currentPage === 'memory'}
            <Memory />
          {:else if $currentPage === 'skills'}
            <Skills />
          {/if}
        </main>

        <!-- Right: Chat Panel -->
        {#if $currentPage !== 'api-settings'}
          <aside id="writing-assistant" class:drawer-open={assistantOpen} class="assistant-panel flex-1 min-w-72 max-w-md bg-base-200 overflow-hidden" aria-label={$t('app.assistant')}>
            <button class="btn btn-ghost btn-sm m-2 mb-0 xl:hidden" on:click={closeAssistant}>{$t('common.close')}</button>
            <ChatPanel bind:this={chatPanel} contextPage={$currentPage} />
          </aside>
        {/if}
      </div>
    {/if}
  </div>

  <!-- Toasts -->
  <div class="fixed top-5 right-5 z-50 flex flex-col gap-2">
    {#each $toastStore as t (t.id)}
      <div class="alert alert-sm {t.type === 'success' ? 'alert-success' : t.type === 'error' ? 'alert-error' : 'alert-info'} toast-enter  max-w-sm">
        <span>{t.msg}</span>
      </div>
    {/each}
  </div>

  <ConfirmModal />
  <StorageErrorModal />
</div>
