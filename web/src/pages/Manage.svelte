<script lang="ts">
  import { onMount } from 'svelte';
  import { formatBytes, getManage, revokeFile, type EventType, type ManageResponse } from '../lib/api';
  import { copyText } from '../lib/clipboard';
  import { errorMessage, formatDateTime, relativeTime, t, type Key } from '../lib/i18n.svelte';

  let { token }: { token: string } = $props();
  const id = $derived(token.split('.')[0] ?? '');
  const shareUrl = $derived(`${window.location.origin}/s/${id}`);

  let data = $state<ManageResponse | null>(null);
  let loading = $state(true);
  let error = $state('');
  let deleting = $state(false);
  let copied = $state(false);
  let copyError = $state(false);

  const eventKey = (type: EventType): Key => `event.${type}`;

  // 保存済みのステータスに、時刻とカウンターから分かる状態を加えたもの。
  const statusLabel = $derived.by(() => {
    if (!data) return '';
    if (data.status === 'deleted') return t('manage.status.deleted');
    if (data.status === 'pending') return t('manage.status.pending');
    if (new Date(data.expiresAt).getTime() <= Date.now()) return t('manage.status.expired');
    if (data.maxDownloads !== undefined && data.downloadCount >= data.maxDownloads) return t('manage.status.exhausted');
    return t('manage.status.active');
  });

  async function load() {
    error = '';
    try {
      data = await getManage(id, token);
    } catch (err) {
      error = errorMessage(err);
    } finally {
      loading = false;
    }
  }

  onMount(load);

  async function revoke() {
    if (!window.confirm(t('manage.confirmDelete'))) return;
    deleting = true;
    error = '';
    try {
      await revokeFile(id, token);
      await load();
    } catch (err) {
      error = errorMessage(err);
    } finally {
      deleting = false;
    }
  }

  async function copyLink() {
    copyError = !(await copyText(shareUrl));
    if (copyError) return;
    copied = true;
    setTimeout(() => (copied = false), 1500);
  }
</script>

<section class="card">
  <h1>{t('manage.title')}</h1>

  {#if loading}
    <p>{t('common.loading')}</p>
  {:else if data}
    <p class="filename">{data.filename}</p>
    <p class="hint">{formatBytes(data.size)}</p>

    <dl>
      <dt>{t('manage.status')}</dt>
      <dd>{statusLabel}</dd>
      <dt>{t('manage.expires')}</dt>
      <dd>{formatDateTime(data.expiresAt)}<span class="hint after">({relativeTime(data.expiresAt)})</span></dd>
      <dt>{t('manage.downloads')}</dt>
      <dd>
        {data.maxDownloads !== undefined
          ? t('manage.downloadsLimited', { count: data.downloadCount, max: data.maxDownloads })
          : t('manage.downloadsUnlimited', { count: data.downloadCount })}
      </dd>
      <dt>{t('manage.password')}</dt>
      <dd>{data.requiresPassword ? t('manage.yes') : t('manage.no')}</dd>
    </dl>

    {#if data.status === 'active'}
      <label for="share">{t('manage.shareLink')}</label>
      <div class="row">
        <input id="share" readonly value={shareUrl} onfocus={(e) => e.currentTarget.select()} />
        <button type="button" onclick={copyLink}>{copied ? t('common.copied') : t('common.copy')}</button>
      </div>
      {#if copyError}
        <p class="error" role="alert">{t('common.copyFailed')}</p>
      {/if}
    {/if}

    <h2>{t('manage.history')}</h2>
    {#if data.events.length === 0}
      <p class="hint">{t('manage.noHistory')}</p>
    {:else}
      <ul class="events">
        {#each data.events as e, i (i)}
          <li>
            <span class:warn-text={e.type === 'password_failed'}>{t(eventKey(e.type))}</span>
            <time datetime={e.at}>{formatDateTime(e.at)}</time>
            {#if e.ipHash}<code title={t('manage.ipTitle')}>{e.ipHash}</code>{/if}
          </li>
        {/each}
      </ul>
    {/if}

    {#if error}
      <p class="error" role="alert">{error}</p>
    {/if}
    {#if data.status !== 'deleted'}
      <button type="button" class="danger" onclick={revoke} disabled={deleting}>
        {deleting ? t('manage.deleting') : t('manage.delete')}
      </button>
    {/if}
  {:else}
    <p class="error" role="alert">{error}</p>
  {/if}

  <a href="/">{t('common.backToTop')}</a>
</section>
