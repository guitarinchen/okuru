import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

// 開発中、SPA はこのプロキシ経由で API を呼ぶため、ブラウザは /api について Vite のオリジンとだけ通信する。
// API_TARGET には `terraform output -raw api_base_url` の値を指定する(scripts/dev.sh を参照)。
// S3 への直接アップロード/ダウンロードは presigned URL を使い、バケットの CORS が必要。
const apiTarget = process.env.API_TARGET ?? 'http://localhost:8080';

export default defineConfig({
  plugins: [svelte()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': { target: apiTarget, changeOrigin: true },
    },
  },
});
