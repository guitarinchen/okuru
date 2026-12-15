<script lang="ts">
  import { ApiError, completeUpload, createUpload, formatBytes, putToS3, type CreateUploadResponse } from '../lib/api';
  import { copyText } from '../lib/clipboard';
  import { errorMessage, t, type Key } from '../lib/i18n.svelte';

  const expiryOptions: { key: Key; seconds: number }[] = [
    { key: 'upload.expiresIn.1h', seconds: 3600 },
    { key: 'upload.expiresIn.6h', seconds: 6 * 3600 },
    { key: 'upload.expiresIn.24h', seconds: 24 * 3600 },
    { key: 'upload.expiresIn.3d', seconds: 3 * 24 * 3600 },
    { key: 'upload.expiresIn.7d', seconds: 7 * 24 * 3600 },
  ];
  const MAX_BYTES = 100 * 1024 * 1024; // 実際の上限はサーバーが強制する。これは早期のフィードバック用

  let file = $state<File | null>(null);
  let fileInput = $state<HTMLInputElement>();
  let dragging = $state(false);
  let expiresIn = $state(24 * 3600);
  let limitDownloads = $state(false);
  let maxDownloads = $state(1);
  let password = $state('');
  let notifyTarget = $state('');

  type Phase = 'idle' | 'uploading' | 'finishing' | 'done';
  let phase = $state<Phase>('idle');
  let loaded = $state(0);
  let speed = $state(0); // 1 秒あたりのバイト数。アップロード開始からの平均
  let error = $state('');
  let result = $state<CreateUploadResponse | null>(null);
  let copied = $state('');
  let copyError = $state(false);
  let controller: AbortController | null = null;

  const tooLarge = $derived(file !== null && file.size > MAX_BYTES);
  const passwordShort = $derived(password.length > 0 && password.length < 8);
  const busy = $derived(phase === 'uploading' || phase === 'finishing');
  const ratio = $derived(file && file.size > 0 ? loaded / file.size : 0);

  function pick(f: File | null) {
    file = f;
    error = '';
  }

  function onFileChange(e: Event) {
    pick((e.currentTarget as HTMLInputElement).files?.[0] ?? null);
  }

  function onDrop(e: DragEvent) {
    e.preventDefault();
    dragging = false;
    if (busy) return;
    const f = e.dataTransfer?.files?.[0];
    if (!f || !fileInput) return;
    // 実際の <input> と同期させ、フォーム検証とキーボード利用者が同じファイルを見られるようにする。
    const dt = new DataTransfer();
    dt.items.add(f);
    fileInput.files = dt.files;
    pick(f);
  }

  async function submit(e: Event) {
    e.preventDefault();
    if (!file || tooLarge || passwordShort) return;
    error = '';
    loaded = 0;
    speed = 0;
    controller = new AbortController();
    const startedAt = Date.now();
    try {
      phase = 'uploading';
      const created = await createUpload({
        filename: file.name,
        size: file.size,
        contentType: file.type || 'application/octet-stream',
        expiresIn,
        maxDownloads: limitDownloads ? maxDownloads : null,
        password: password || undefined,
        notifyTarget: notifyTarget.trim() || undefined,
      });
      await putToS3(
        created.upload,
        file,
        (l) => {
          loaded = l;
          const seconds = (Date.now() - startedAt) / 1000;
          if (seconds > 0.5) speed = l / seconds;
        },
        controller.signal,
      );
      phase = 'finishing';
      await completeUpload(created.id, created.manageToken);
      result = created;
      phase = 'done';
    } catch (err) {
      error = err instanceof ApiError && err.code === 'aborted' ? t('upload.cancelled') : errorMessage(err);
      phase = 'idle';
    } finally {
      controller = null;
    }
  }

  async function copy(label: string, text: string) {
    copyError = !(await copyText(text));
    if (copyError) return;
    copied = label;
    setTimeout(() => (copied = ''), 1500);
  }

  function reset() {
    file = null;
    password = '';
    notifyTarget = '';
    result = null;
    phase = 'idle';
    loaded = 0;
    copyError = false;
  }
</script>

{#if phase === 'done' && result}
  <section class="card">
    <h1>{t('upload.doneTitle')}</h1>

    <label for="share">{t('upload.shareLink')}</label>
    <div class="row">
      <input id="share" readonly value={result.shareUrl} onfocus={(e) => e.currentTarget.select()} />
      <button type="button" onclick={() => copy('share', result!.shareUrl)}
        >{copied === 'share' ? t('common.copied') : t('common.copy')}</button
      >
    </div>

    <label for="manage">{t('upload.manageLink')}</label>
    <div class="row">
      <input id="manage" readonly value={result.manageUrl} onfocus={(e) => e.currentTarget.select()} />
      <button type="button" onclick={() => copy('manage', result!.manageUrl)}
        >{copied === 'manage' ? t('common.copied') : t('common.copy')}</button
      >
    </div>
    {#if copyError}
      <p class="error" role="alert">{t('common.copyFailed')}</p>
    {/if}
    <p class="warn">{t('upload.manageWarn')}</p>

    <a href={new URL(result.manageUrl).pathname}>{t('upload.openManage')}</a>
    <button type="button" class="secondary" onclick={reset}>{t('upload.another')}</button>
  </section>
{:else}
  <form class="card" onsubmit={submit}>
    <h1>{t('upload.title')}</h1>

    <label for="file">{t('upload.file', { max: formatBytes(MAX_BYTES) })}</label>
    <div
      class="drop"
      class:active={dragging}
      class:filled={file !== null}
      role="presentation"
      ondragover={(e) => {
        e.preventDefault();
        if (!busy) dragging = true;
      }}
      ondragleave={() => (dragging = false)}
      ondrop={onDrop}
    >
      <!-- ネイティブのコントロールはブラウザの言語で文言("Choose file" / "No file chosen")を表示するため、
           視覚的に隠し(フォーカスと検証は有効のまま)、この label をボタンとして使う。 -->
      <input
        id="file"
        class="visually-hidden"
        type="file"
        bind:this={fileInput}
        onchange={onFileChange}
        disabled={busy}
        required
      />
      {#if file}
        <p class="filename">{file.name}</p>
        <p class="hint">{formatBytes(file.size)}</p>
      {/if}
      <label for="file" class="button secondary" class:disabled={busy}>
        {file ? t('upload.chooseOther') : t('upload.choose')}
      </label>
      {#if !file}
        <p class="hint">{t('upload.dropHint')}</p>
      {/if}
    </div>
    {#if tooLarge}
      <p class="error" role="alert">{t('upload.tooLarge', { max: formatBytes(MAX_BYTES) })}</p>
    {/if}

    <label for="expires">{t('upload.expires')}</label>
    <select id="expires" bind:value={expiresIn} disabled={busy}>
      {#each expiryOptions as o (o.seconds)}
        <option value={o.seconds}>{t(o.key)}</option>
      {/each}
    </select>

    <label class="check">
      <input type="checkbox" bind:checked={limitDownloads} disabled={busy} />
      {t('upload.limit')}
    </label>
    {#if limitDownloads}
      <input
        type="number"
        inputmode="numeric"
        min="1"
        max="100"
        bind:value={maxDownloads}
        disabled={busy}
        aria-label={t('upload.maxDownloads')}
      />
    {/if}

    <label for="password">{t('upload.password')}</label>
    <input
      id="password"
      type="password"
      autocomplete="new-password"
      maxlength="128"
      aria-invalid={passwordShort}
      bind:value={password}
      disabled={busy}
    />
    {#if passwordShort}
      <p class="error" role="alert">{t('upload.passwordShort')}</p>
    {/if}

    <label for="notify">{t('upload.notify')}</label>
    <input
      id="notify"
      type="email"
      autocomplete="email"
      placeholder="you@example.com"
      bind:value={notifyTarget}
      disabled={busy}
    />

    {#if busy}
      <progress
        max="1"
        value={phase === 'finishing' ? 1 : ratio}
        aria-label={t('upload.uploading', { percent: Math.round(ratio * 100) })}
      ></progress>
      <p class="hint" aria-live="polite">
        {#if phase === 'finishing'}
          {t('upload.finishing')}
        {:else}
          {t('upload.uploading', { percent: Math.round(ratio * 100) })}
          {#if file && speed > 0}
            <br />{t('upload.uploadingDetail', {
              loaded: formatBytes(loaded),
              total: formatBytes(file.size),
              speed: formatBytes(speed),
            })}
          {/if}
        {/if}
      </p>
    {/if}
    {#if error}
      <p class="error" role="alert">{error}</p>
    {/if}

    {#if phase === 'uploading'}
      <button type="button" class="secondary" onclick={() => controller?.abort()}>{t('upload.cancel')}</button>
    {:else}
      <button type="submit" disabled={!file || tooLarge || passwordShort || busy}>{t('upload.submit')}</button>
    {/if}
  </form>
{/if}
