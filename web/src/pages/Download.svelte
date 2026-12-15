<script lang="ts">
  import { onMount } from 'svelte';
  import { formatBytes, getFile, issueDownload, messageFor, type FileInfo } from '../lib/api';

  let { id }: { id: string } = $props();

  let info = $state<FileInfo | null>(null);
  let loading = $state(true);
  let error = $state('');
  let downloading = $state(false);

  onMount(async () => {
    try {
      info = await getFile(id);
    } catch (err) {
      error = messageFor(err);
    } finally {
      loading = false;
    }
  });

  async function download() {
    error = '';
    downloading = true;
    try {
      // Issuing the URL consumes one download (D6). The URL is short-lived and carries
      // Content-Disposition, so navigating to it saves the file with its original name.
      const d = await issueDownload(id);
      window.location.assign(d.url);
    } catch (err) {
      error = messageFor(err);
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
    <p class="filename">{info.filename}</p>
    {#if info.size !== undefined}
      <p class="hint">{formatBytes(info.size)}</p>
    {/if}
    <p class="hint">有効期限: {new Date(info.expiresAt).toLocaleString('ja-JP')}</p>
    {#if error}
      <p class="error" role="alert">{error}</p>
    {/if}
    <button type="button" onclick={download} disabled={downloading}>{downloading ? '準備中…' : 'ダウンロード'}</button>
  {:else}
    <h1>ダウンロードできません</h1>
    <p class="error" role="alert">{error}</p>
  {/if}
</section>
