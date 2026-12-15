<script lang="ts">
  import Upload from './pages/Upload.svelte';
  import Download from './pages/Download.svelte';
  import Manage from './pages/Manage.svelte';

  // Minimal path-based routing: /, /s/{id}, /m/{manageToken}
  const path = window.location.pathname;
  const share = /^\/s\/([^/]+)$/.exec(path);
  const manage = /^\/m\/([^/]+)$/.exec(path);
</script>

<header>
  <a href="/" class="brand">okuru</a>
  <span class="tagline">期限・回数つきのファイル受け渡し</span>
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
