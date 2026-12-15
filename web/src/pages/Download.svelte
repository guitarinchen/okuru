<script lang="ts">
  import { onMount } from 'svelte';
  import { ApiError, formatBytes, formatDateTime, getFile, issueDownload, messageFor, type FileInfo } from '../lib/api';

  let { id }: { id: string } = $props();

  let info = $state<FileInfo | null>(null);
  let loading = $state(true);
  let loadError = $state('');
  let error = $state('');
  let downloading = $state(false);
  let password = $state('');
  // Name and size are revealed by the server only after a correct password.
  let revealed = $state<{ filename: string; size: number } | null>(null);
  let locked = $state(false);

  onMount(async () => {
    try {
      info = await getFile(id);
    } catch (err) {
      loadError = messageFor(err);
    } finally {
      loading = false;
    }
  });

  async function download(e: Event) {
    e.preventDefault();
    error = '';
    downloading = true;
    try {
      // Issuing the URL consumes one download (D6). The URL is short-lived and carries
      // Content-Disposition, so navigating to it saves the file with its original name.
      const d = await issueDownload(id, info?.requiresPassword ? password : undefined);
      revealed = { filename: d.filename, size: d.size };
      window.location.assign(d.url);
    } catch (err) {
      error = messageFor(err);
      locked = err instanceof ApiError && err.code === 'locked';
      if (err instanceof ApiError && (err.code === 'expired' || err.code === 'exhausted' || err.code === 'not_found')) {
        info = null;
        loadError = error;
      }
    } finally {
      downloading = false;
    }
  }
</script>

<section class="card">
  {#if loading}
    <p>読み込み中…</p>
  {:else if info}
    <h1>ファイルが届いています</h1>

    {#if revealed}
      <p class="filename">{revealed.filename}</p>
      <p class="hint">{formatBytes(revealed.size)}</p>
    {:else if info.requiresPassword}
      <p class="hint">このファイルはパスワードで保護されています。</p>
    {:else}
      <p class="filename">{info.filename}</p>
      {#if info.size !== undefined}
        <p class="hint">{formatBytes(info.size)}</p>
      {/if}
    {/if}
    <p class="hint">有効期限: {formatDateTime(info.expiresAt)}</p>

    <form onsubmit={download}>
      {#if info.requiresPassword}
        <label for="password">パスワード</label>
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
      <button type="submit" disabled={downloading || locked}>{downloading ? '準備中…' : 'ダウンロード'}</button>
    </form>
  {:else}
    <h1>ダウンロードできません</h1>
    <p class="error" role="alert">{loadError}</p>
  {/if}
</section>
