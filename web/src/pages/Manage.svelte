<script lang="ts">
  // Placeholder: the manage screen (status, history, revoke) arrives in Phase 2.
  let { token }: { token: string } = $props();
  const id = $derived(token.split('.')[0] ?? '');
</script>

<section class="card">
  <h1>管理画面</h1>
  <p>ファイル <code>{id}</code> の管理画面は、次のフェーズで実装します。</p>
  <a href="/">トップへ戻る</a>
</section>
