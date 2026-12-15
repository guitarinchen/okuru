<script lang="ts">
  import {
    completeUpload,
    createUpload,
    formatBytes,
    messageFor,
    putToS3,
    type CreateUploadResponse,
  } from '../lib/api';

  const expiryOptions = [
    { label: '1 時間', seconds: 3600 },
    { label: '6 時間', seconds: 6 * 3600 },
    { label: '24 時間', seconds: 24 * 3600 },
    { label: '3 日', seconds: 3 * 24 * 3600 },
    { label: '7 日', seconds: 7 * 24 * 3600 },
  ];
  const MAX_BYTES = 100 * 1024 * 1024; // server enforces the real limit; this is for early feedback

  let file = $state<File | null>(null);
  let expiresIn = $state(24 * 3600);
  let limitDownloads = $state(false);
  let maxDownloads = $state(1);
  let password = $state('');
  let notifyTarget = $state('');

  type Phase = 'idle' | 'uploading' | 'finishing' | 'done';
  let phase = $state<Phase>('idle');
  let progress = $state(0);
  let error = $state('');
  let result = $state<CreateUploadResponse | null>(null);
  let copied = $state('');

  const tooLarge = $derived(file !== null && file.size > MAX_BYTES);
  const busy = $derived(phase === 'uploading' || phase === 'finishing');

  function onFileChange(e: Event) {
    file = (e.currentTarget as HTMLInputElement).files?.[0] ?? null;
    error = '';
  }

  async function submit(e: Event) {
    e.preventDefault();
    if (!file || tooLarge) return;
    error = '';
    progress = 0;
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
      await putToS3(created.upload, file, (r) => (progress = r));
      phase = 'finishing';
      await completeUpload(created.id, created.manageToken);
      result = created;
      phase = 'done';
    } catch (err) {
      error = messageFor(err);
      phase = 'idle';
    }
  }

  async function copy(label: string, text: string) {
    await navigator.clipboard.writeText(text);
    copied = label;
    setTimeout(() => (copied = ''), 1500);
  }

  function reset() {
    file = null;
    password = '';
    notifyTarget = '';
    result = null;
    phase = 'idle';
    progress = 0;
  }
</script>

{#if phase === 'done' && result}
  <section class="card">
    <h1>アップロードしました</h1>

    <label for="share">共有リンク(受信者に送る)</label>
    <div class="row">
      <input id="share" readonly value={result.shareUrl} onfocus={(e) => e.currentTarget.select()} />
      <button type="button" onclick={() => copy('share', result!.shareUrl)}
        >{copied === 'share' ? 'コピーしました' : 'コピー'}</button
      >
    </div>

    <label for="manage">管理リンク(自分だけが保管する)</label>
    <div class="row">
      <input id="manage" readonly value={result.manageUrl} onfocus={(e) => e.currentTarget.select()} />
      <button type="button" onclick={() => copy('manage', result!.manageUrl)}
        >{copied === 'manage' ? 'コピーしました' : 'コピー'}</button
      >
    </div>
    <p class="warn">管理リンクはこの画面でしか表示されません。必要なら今保存してください。</p>

    <a href={new URL(result.manageUrl).pathname}>管理画面を開く</a>
    <button type="button" class="secondary" onclick={reset}>別のファイルを送る</button>
  </section>
{:else}
  <form class="card" onsubmit={submit}>
    <h1>ファイルを送る</h1>

    <label for="file">ファイル(最大 100 MB)</label>
    <input id="file" type="file" onchange={onFileChange} disabled={busy} required />
    {#if file}
      <p class="hint">{file.name} — {formatBytes(file.size)}</p>
    {/if}
    {#if tooLarge}
      <p class="error">ファイルサイズが上限(100 MB)を超えています。</p>
    {/if}

    <label for="expires">有効期限</label>
    <select id="expires" bind:value={expiresIn} disabled={busy}>
      {#each expiryOptions as o (o.seconds)}
        <option value={o.seconds}>{o.label}</option>
      {/each}
    </select>

    <label class="check">
      <input type="checkbox" bind:checked={limitDownloads} disabled={busy} />
      ダウンロード回数を制限する
    </label>
    {#if limitDownloads}
      <input
        type="number"
        min="1"
        max="100"
        bind:value={maxDownloads}
        disabled={busy}
        aria-label="最大ダウンロード回数"
      />
    {/if}

    <label for="password">パスワード(任意、8〜128 文字)</label>
    <input
      id="password"
      type="password"
      autocomplete="new-password"
      minlength="8"
      maxlength="128"
      bind:value={password}
      disabled={busy}
    />

    <label for="notify">ダウンロード通知の宛先(任意)</label>
    <input
      id="notify"
      type="email"
      autocomplete="email"
      placeholder="you@example.com"
      bind:value={notifyTarget}
      disabled={busy}
    />

    {#if busy}
      <progress max="1" value={phase === 'finishing' ? 1 : progress}></progress>
      <p class="hint">{phase === 'finishing' ? '仕上げています…' : `アップロード中… ${Math.round(progress * 100)}%`}</p>
    {/if}
    {#if error}
      <p class="error" role="alert">{error}</p>
    {/if}

    <button type="submit" disabled={!file || tooLarge || busy}>アップロード</button>
  </form>
{/if}
