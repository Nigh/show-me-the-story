<script>
  import { onMount } from 'svelte';
  import { api } from '../lib/api.js';
  import { apiConfig, apiTestResult, addToast, taskRunning } from '../lib/stores.js';
  import { resolveChatCompletionsURL } from '../lib/apiUrl.js';
  import { t } from '../lib/i18n/index.js';

  let local = { base_url: '', url_strict: false, model: '', api_key: '', http_timeout_seconds: 600, max_tokens: 32768, context_budget_tokens: 300000, manual_context: false, manual_output: false };
  let testing = false, loadingModels = false, models = [], modelsError = '', modelsEndpoint = '', snapshot = '';
  const endpointKey = c => JSON.stringify([c.base_url, !!c.url_strict, c.api_key]);
  const testKey = c => JSON.stringify([c.base_url, !!c.url_strict, c.model, c.api_key, c.http_timeout_seconds, c.max_tokens, c.context_budget_tokens, c.manual_context, c.manual_output]);
  $: readOnly = $apiConfig?.editable === false;
  $: if ($apiConfig) {
    const next = JSON.stringify($apiConfig);
    if (next !== snapshot) { local = { ...local, ...$apiConfig, url_strict: !!$apiConfig.url_strict }; snapshot = next; }
  }
  $: if (modelsEndpoint && modelsEndpoint !== endpointKey(local)) { models = []; modelsError = ''; modelsEndpoint = ''; }
  $: selectedModel = models.find(m => m.id === local.model);
  $: savedModel = $apiConfig && endpointKey(local) === endpointKey($apiConfig) && local.model === $apiConfig.model ? $apiConfig : null;
  $: providerWindow = selectedModel?.context_window || savedModel?.provider_context || 0;
  $: providerOutput = selectedModel?.max_output_tokens || savedModel?.provider_output || 0;
  $: windowTokens = local.manual_context ? local.context_budget_tokens : providerWindow || 300000;
  $: headroom = Math.max(4096, Math.floor(windowTokens / 20));
  $: outputCap = Math.max(0, Math.min(windowTokens - headroom - 8192, providerOutput || Infinity));
  $: outputTokens = local.manual_output ? local.max_tokens : Math.min(32768, outputCap);
  $: invalidBudget = !Number.isInteger(windowTokens) || !Number.isInteger(outputTokens) || outputTokens < 8192 || outputTokens > outputCap || (providerWindow > 0 && windowTokens > providerWindow);
  $: inputBudget = windowTokens - headroom - outputTokens;
  $: resolvedURL = resolveChatCompletionsURL(local.base_url, !!local.url_strict);
  $: if ($apiTestResult && testKey(local) !== $apiTestResult.sig) apiTestResult.set(null);

  onMount(async () => {
    try { apiConfig.set(await api('GET', '/api/config/api')); } catch (e) { addToast(e.message, 'error'); }
  });

  async function loadModels() {
    if (loadingModels) return;
    loadingModels = true; modelsError = '';
    const key = endpointKey(local); modelsEndpoint = key;
    try {
      const result = await api('POST', '/api/config/api/models', { ...local });
      if (key === endpointKey(local)) models = result;
    } catch (e) {
      if (key === endpointKey(local)) { models = []; modelsError = e.message; }
    } finally { loadingModels = false; }
  }

  async function test() {
    testing = true;
    const sig = testKey(local);
    try {
      const result = await api('POST', '/api/config/api/test', local);
      apiTestResult.set({ ok: true, model: result.model, sig });
      addToast($t('config.api.testOk', { model: result.model }), 'success');
      await loadModels();
    } catch (e) { apiTestResult.set({ ok: false, error: e.message, sig }); addToast(e.message, 'error'); }
    finally { testing = false; }
  }

  async function save() {
    if (readOnly) return;
    try {
      const saved = await api('PUT', '/api/config/api', local);
      apiConfig.set(saved);
      addToast($t('config.api.saved'), 'success');
    } catch (e) { addToast(e.message, 'error'); }
  }
</script>

<section class="api-settings-form space-y-4 mx-auto w-full max-w-2xl">
  <header>
    <h1 class="text-xl font-semibold">{$t('config.api.title')}</h1>
    <p class="text-sm text-base-content/65 mt-1">{$t('config.api.globalHint')}</p>
    {#if readOnly}<p class="text-sm text-base-content/75 mt-1">{$t('config.api.readOnly')}</p>{/if}
  </header>
  <div class="card bg-base-200"><div class="card-body p-4 gap-3">
    <div>
      <label class="text-sm text-base-content/75 mb-1 block" for="api-base-url">{$t('config.api.baseUrl')}</label>
      <input id="api-base-url" type="text" class="input input-sm w-full" bind:value={local.base_url} placeholder="https://api.openai.com/v1" disabled={readOnly || $taskRunning || testing} />
      <label class="label cursor-pointer justify-start gap-2 py-1 px-0 min-h-0">
        <input type="checkbox" class="toggle toggle-xs" bind:checked={local.url_strict} disabled={readOnly || $taskRunning || testing} />
        <span class="text-xs text-base-content/70">{$t('config.api.urlStrict')}</span>
      </label>
      <p class="text-xs text-base-content/60">{$t('config.api.urlStrictHint')}</p>
      {#if resolvedURL}<p class="text-xs text-base-content/75 break-all mt-1">{$t('config.api.resolvedUrl')}: <code class="font-mono text-primary">{resolvedURL}</code></p>{/if}
    </div>
    <div class="grid sm:grid-cols-2 gap-3">
      <div class="sm:col-span-2">
        <label for="api-model" class="text-sm text-base-content/75 mb-1 block">{$t('config.api.model')}</label>
        <div class="flex gap-2">
          <input id="api-model" type="text" list="api-model-options" class="input input-sm w-full min-w-0" bind:value={local.model} placeholder="gpt-4" disabled={readOnly || $taskRunning || testing} aria-describedby="api-model-hint" />
          <datalist id="api-model-options">{#each models as model (model.id)}<option value={model.id}></option>{/each}</datalist>
          <button class="btn btn-outline btn-sm shrink-0" disabled={$taskRunning || testing || loadingModels || !local.base_url.trim()} on:click={loadModels}>{$t(loadingModels ? 'config.api.modelsLoading' : 'config.api.modelsLoad')}</button>
        </div>
        <p id="api-model-hint" class="text-xs text-base-content/65 mt-1">{$t('config.api.modelsHint')}</p>
        <p class="text-xs text-base-content/65" aria-live="polite">{providerWindow > 0 ? $t('config.api.modelWindow', { n: providerWindow.toLocaleString() }) : $t('config.api.modelWindowUnknown')}</p>
        {#if modelsError}<p class="text-sm text-error" role="status">{modelsError}</p>{:else if modelsEndpoint && !loadingModels && !models.length}<p class="text-xs text-base-content/65" role="status">{$t('config.api.modelsEmpty')}</p>{/if}
      </div>
      <div><label for="api-timeout" class="text-sm text-base-content/75 mb-1 block">{$t('config.api.timeout')}</label><input id="api-timeout" type="number" class="input input-sm w-full" bind:value={local.http_timeout_seconds} disabled={readOnly || $taskRunning || testing} /></div>
      <div>
        <label for="api-context" class="text-sm block">{$t('config.api.contextTokens')}</label>
        <label class="label text-sm"><input type="checkbox" class="checkbox checkbox-sm" checked={local.manual_context} on:change={e => { if (e.currentTarget.checked) local.context_budget_tokens = windowTokens; local.manual_context = e.currentTarget.checked; }} disabled={readOnly || $taskRunning || testing} />{$t('config.api.manualBudget')}</label>
        {#if local.manual_context}
          <input id="api-context" type="number" class="input input-sm w-full" min="20480" max={providerWindow || undefined} bind:value={local.context_budget_tokens} disabled={readOnly || $taskRunning || testing} />
        {:else}
          <output id="api-context" class="block text-sm">{windowTokens.toLocaleString()}</output>
        {/if}
      </div>
      <div>
        <label for="api-max-tokens" class="text-sm block">{$t('config.api.maxTokens')}</label>
        <label class="label text-sm"><input type="checkbox" class="checkbox checkbox-sm" checked={local.manual_output} on:change={e => { if (e.currentTarget.checked) local.max_tokens = outputTokens; local.manual_output = e.currentTarget.checked; }} disabled={readOnly || $taskRunning || testing} />{$t('config.api.manualBudget')}</label>
        {#if local.manual_output}
          <input id="api-max-tokens" type="number" class="input input-sm w-full" min="8192" max={outputCap} bind:value={local.max_tokens} disabled={readOnly || $taskRunning || testing} />
        {:else}
          <output id="api-max-tokens" class="block text-sm">{outputTokens.toLocaleString()}</output>
        {/if}
        {#if outputCap >= 8192}<p class="text-xs text-base-content/65">{$t('config.api.outputRange', { max: outputCap.toLocaleString() })}</p>{/if}
      </div>
      <div class="sm:col-span-2"><label for="api-key" class="text-sm text-base-content/75 mb-1 block">{$t('config.api.key')}</label><input id="api-key" type="password" class="input input-sm w-full" bind:value={local.api_key} placeholder="sk-..." disabled={readOnly || $taskRunning || testing} autocomplete="new-password" /></div>
    </div>
    {#if invalidBudget}
      <p class="alert alert-error text-sm" role="alert">{$t('config.api.invalidBudget')}</p>
    {:else if inputBudget < 16384}
      <p class="alert alert-warning text-sm" role="status">{$t('config.api.smallBudget')}</p>
    {/if}
    {#if $apiTestResult}<p class="text-sm rounded-md border px-3 py-2 {$apiTestResult.ok ? 'border-success/40 bg-success/10 text-success' : 'border-error/40 bg-error/10 text-error'}" role="status">{$apiTestResult.ok ? $t('config.api.testResultOk', { model: $apiTestResult.model }) : $t('config.api.testResultFail', { error: $apiTestResult.error })}</p>{/if}
    <div class="flex flex-wrap justify-end gap-2">
      <button class="btn btn-outline btn-sm" on:click={test} disabled={$taskRunning || testing}>{testing ? $t('config.api.testing') : $t('config.api.test')}</button>
      <button class="btn btn-primary btn-sm" on:click={save} disabled={readOnly || $taskRunning || testing || invalidBudget}>{$t('common.save')}</button>
    </div>
  </div></div>
</section>
