<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { ApiError, formatBytes, getFile, issueDownload, type FileInfo } from '../lib/api';
  import { errorMessage, formatDateTime, formatDuration, relativeTime, t } from '../lib/i18n.svelte';

  let { id }: { id: string } = $props();

  let info = $state<FileInfo | null>(null);
  let loading = $state(true);
  let loadError = $state('');
  let retryable = $state(false); // ネットワーク障害は再読み込みで成功しうるが、「見つからない」は成功しない
  let error = $state('');
  let downloading = $state(false);
  let started = $state(false);
  let password = $state('');
  // 名前とサイズは、パスワードが正しい場合にのみサーバーが開示する。
  let revealed = $state<{ filename: string; size: number } | null>(null);
  // ロックのカウントダウン。ロックが終わるエポックミリ秒と、ユーザーに表示する残り秒数。
  let lockEndsAt = $state(0);
  let remaining = $state(0);
  let timer: ReturnType<typeof setInterval> | undefined;

  const locked = $derived(remaining > 0);

  async function load() {
    loading = true;
    loadError = '';
    try {
      info = await getFile(id);
    } catch (err) {
      loadError = errorMessage(err);
      retryable = err instanceof ApiError && (err.code === 'network' || err.status >= 500);
    } finally {
      loading = false;
    }
  }

  onMount(load);
  onDestroy(() => clearInterval(timer));

  function startCountdown(seconds: number) {
    lockEndsAt = Date.now() + seconds * 1000;
    remaining = seconds;
    clearInterval(timer);
    timer = setInterval(() => {
      remaining = Math.max(0, Math.ceil((lockEndsAt - Date.now()) / 1000));
      if (remaining === 0) {
        clearInterval(timer);
        error = '';
      }
    }, 1000);
  }

  async function download(e: Event) {
    e.preventDefault();
    error = '';
    started = false;
    downloading = true;
    try {
      // URL の発行で、ダウンロード回数を 1 回消費する(D6)。URL は短命で
      // Content-Disposition を含むため、遷移すると元のファイル名で保存される。
      const d = await issueDownload(id, info?.requiresPassword ? password : undefined);
      revealed = { filename: d.filename, size: d.size };
      started = true;
      window.location.assign(d.url);
    } catch (err) {
      error = errorMessage(err);
      if (err instanceof ApiError) {
        if (err.code === 'locked') startCountdown(err.retryAfter ?? 60);
        if (err.code === 'invalid_password') password = '';
        if (err.code === 'expired' || err.code === 'exhausted' || err.code === 'not_found') {
          info = null;
          loadError = error;
          retryable = false;
        }
      }
    } finally {
      downloading = false;
    }
  }
</script>

<section class="card">
  {#if loading}
    <p>{t('common.loading')}</p>
  {:else if info}
    <h1>{t('download.title')}</h1>

    {#if revealed}
      <p class="filename">{revealed.filename}</p>
      <p class="hint">{formatBytes(revealed.size)}</p>
    {:else if info.requiresPassword}
      <p class="hint">{t('download.protected')}</p>
    {:else}
      <p class="filename">{info.filename}</p>
      {#if info.size !== undefined}
        <p class="hint">{formatBytes(info.size)}</p>
      {/if}
    {/if}
    <p class="hint">
      {t('download.expires', { date: formatDateTime(info.expiresAt), relative: relativeTime(info.expiresAt) })}
    </p>

    <form onsubmit={download}>
      {#if info.requiresPassword}
        <label for="password">{t('download.password')}</label>
        <input
          id="password"
          type="password"
          autocomplete="off"
          bind:value={password}
          disabled={downloading || locked}
          required
        />
      {/if}
      {#if error}
        <p class="error" role="alert">{error}</p>
      {/if}
      {#if locked}
        <p class="warn" aria-live="polite">{t('download.unlocksIn', { time: formatDuration(remaining) })}</p>
      {/if}
      {#if started}
        <p class="hint" aria-live="polite">{t('download.started')}</p>
      {/if}
      <button type="submit" disabled={downloading || locked}>
        {downloading ? t('download.preparing') : t('download.submit')}
      </button>
    </form>
  {:else}
    <h1>{t('download.unavailable')}</h1>
    <p class="error" role="alert">{loadError}</p>
    {#if retryable}
      <button type="button" class="secondary" onclick={load}>{t('download.retry')}</button>
    {/if}
  {/if}
</section>
