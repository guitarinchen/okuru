<script lang="ts">
  import { onMount } from 'svelte';
  import {
    formatBytes,
    formatDateTime,
    getManage,
    messageFor,
    revokeFile,
    type EventType,
    type ManageResponse,
  } from '../lib/api';

  let { token }: { token: string } = $props();
  const id = $derived(token.split('.')[0] ?? '');
  const shareUrl = $derived(`${window.location.origin}/s/${id}`);

  let data = $state<ManageResponse | null>(null);
  let loading = $state(true);
  let error = $state('');
  let deleting = $state(false);
  let copied = $state(false);

  const eventLabels: Record<EventType, string> = {
    created: 'アップロード開始',
    completed: 'アップロード完了',
    download_issued: 'ダウンロード',
    password_failed: 'パスワード失敗',
    revoked: '削除(手動)',
    deleted: '削除',
  };

  // Stored status plus what the clock and counters say.
  const statusLabel = $derived.by(() => {
    if (!data) return '';
    if (data.status === 'deleted') return '削除済み';
    if (data.status === 'pending') return 'アップロード未完了';
    if (new Date(data.expiresAt).getTime() <= Date.now()) return '期限切れ';
    if (data.maxDownloads !== undefined && data.downloadCount >= data.maxDownloads) return '回数上限に到達';
    return '公開中';
  });

  async function load() {
    error = '';
    try {
      data = await getManage(id, token);
    } catch (err) {
      error = messageFor(err);
    } finally {
      loading = false;
    }
  }

  onMount(load);

  async function revoke() {
    if (!window.confirm('このファイルを今すぐ削除します。元に戻せません。よろしいですか?')) return;
    deleting = true;
    error = '';
    try {
      await revokeFile(id, token);
      await load();
    } catch (err) {
      error = messageFor(err);
    } finally {
      deleting = false;
    }
  }

  async function copyLink() {
    await navigator.clipboard.writeText(shareUrl);
    copied = true;
    setTimeout(() => (copied = false), 1500);
  }
</script>

<section class="card">
  <h1>管理画面</h1>

  {#if loading}
    <p>読み込み中…</p>
  {:else if data}
    <p class="filename">{data.filename}</p>
    <p class="hint">{formatBytes(data.size)}</p>

    <dl>
      <dt>状態</dt>
      <dd>{statusLabel}</dd>
      <dt>有効期限</dt>
      <dd>{formatDateTime(data.expiresAt)}</dd>
      <dt>ダウンロード</dt>
      <dd>
        {data.downloadCount} 回{data.maxDownloads !== undefined ? ` / 上限 ${data.maxDownloads} 回` : '(上限なし)'}
      </dd>
      <dt>パスワード</dt>
      <dd>{data.requiresPassword ? 'あり' : 'なし'}</dd>
    </dl>

    {#if data.status === 'active'}
      <label for="share">共有リンク</label>
      <div class="row">
        <input id="share" readonly value={shareUrl} onfocus={(e) => e.currentTarget.select()} />
        <button type="button" onclick={copyLink}>{copied ? 'コピーしました' : 'コピー'}</button>
      </div>
    {/if}

    <h2>履歴</h2>
    {#if data.events.length === 0}
      <p class="hint">履歴はありません。</p>
    {:else}
      <ul class="events">
        {#each data.events as e, i (i)}
          <li>
            <span class:warn-text={e.type === 'password_failed'}>{eventLabels[e.type] ?? e.type}</span>
            <time datetime={e.at}>{formatDateTime(e.at)}</time>
            {#if e.ipHash}<code title="IP アドレスのハッシュ(元の IP は保存していません)">{e.ipHash}</code>{/if}
          </li>
        {/each}
      </ul>
    {/if}

    {#if error}
      <p class="error" role="alert">{error}</p>
    {/if}
    {#if data.status !== 'deleted'}
      <button type="button" class="danger" onclick={revoke} disabled={deleting}>
        {deleting ? '削除中…' : '今すぐ削除する'}
      </button>
    {/if}
  {:else}
    <p class="error" role="alert">{error}</p>
  {/if}

  <a href="/">トップへ戻る</a>
</section>
