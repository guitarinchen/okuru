<script lang="ts">
  import Upload from './pages/Upload.svelte';
  import Download from './pages/Download.svelte';
  import Manage from './pages/Manage.svelte';
  import { t, toggleLocale } from './lib/i18n.svelte';

  // パスに基づく最小限のルーティング: /、/s/{id}、/m/{manageToken}
  const path = window.location.pathname;
  const share = /^\/s\/([^/]+)$/.exec(path);
  const manage = /^\/m\/([^/]+)$/.exec(path);
</script>

<header>
  <a href="/" class="brand">okuru</a>
  <span class="tagline">{t('app.tagline')}</span>
  <button type="button" class="lang" onclick={toggleLocale}>{t('app.lang')}</button>
</header>

<main>
  {#if share?.[1]}
    <Download id={decodeURIComponent(share[1])} />
  {:else if manage?.[1]}
    <Manage token={decodeURIComponent(manage[1])} />
  {:else}
    <Upload />
  {/if}
</main>
