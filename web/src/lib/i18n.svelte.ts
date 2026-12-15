// 小さな i18n 層。日本語が正であり、英語はすべてのキーを備えなければならない(下の Record 型で強制)。
// ロケールはリアクティブな $state なので、t() やフォーマット用ヘルパーを呼ぶコンポーネントは、
// ロケールが変わると再描画される。

import { ApiError } from './api';

const ja = {
  'app.tagline': '期限・回数つきのファイル受け渡し',
  'app.lang': 'English',
  'common.loading': '読み込み中…',
  'common.copy': 'コピー',
  'common.copied': 'コピーしました',
  'common.copyFailed': 'コピーできませんでした。手動で選択してコピーしてください。',
  'common.backToTop': 'トップへ戻る',

  'upload.title': 'ファイルを送る',
  'upload.file': 'ファイル(最大 {max})',
  'upload.choose': 'ファイルを選択',
  'upload.chooseOther': 'ファイルを変更',
  'upload.dropHint': 'またはここにファイルをドロップ',
  'upload.tooLarge': 'ファイルサイズが上限({max})を超えています。',
  'upload.expires': '有効期限',
  'upload.limit': 'ダウンロード回数を制限する',
  'upload.maxDownloads': '最大ダウンロード回数',
  'upload.password': 'パスワード(任意、8〜128 文字)', // betterleaks:allow
  'upload.passwordShort': 'パスワードは 8 文字以上にしてください。',
  'upload.notify': 'ダウンロード通知の宛先(任意)',
  'upload.submit': 'アップロード',
  'upload.cancel': 'キャンセル',
  'upload.uploading': 'アップロード中… {percent}%',
  'upload.uploadingDetail': '{loaded} / {total}({speed}/秒)',
  'upload.finishing': '仕上げています…',
  'upload.cancelled': 'アップロードをキャンセルしました。',
  'upload.doneTitle': 'アップロードしました',
  'upload.shareLink': '共有リンク(受信者に送る)',
  'upload.manageLink': '管理リンク(自分だけが保管する)',
  'upload.manageWarn': '管理リンクはこの画面でしか表示されません。必要なら今保存してください。',
  'upload.openManage': '管理画面を開く',
  'upload.another': '別のファイルを送る',
  'upload.expiresIn.1h': '1 時間',
  'upload.expiresIn.6h': '6 時間',
  'upload.expiresIn.24h': '24 時間',
  'upload.expiresIn.3d': '3 日',
  'upload.expiresIn.7d': '7 日',

  'download.title': 'ファイルが届いています',
  'download.protected': 'このファイルはパスワードで保護されています。',
  'download.expires': '有効期限: {date}({relative})',
  'download.password': 'パスワード', // betterleaks:allow
  'download.submit': 'ダウンロード',
  'download.preparing': '準備中…',
  'download.started': 'ダウンロードを開始しました。始まらない場合は、もう一度押してください。',
  'download.unavailable': 'ダウンロードできません',
  'download.retry': '再読み込み',
  'download.unlocksIn': 'あと {time} でもう一度試せます。',

  'manage.title': '管理画面',
  'manage.status': '状態',
  'manage.expires': '有効期限',
  'manage.downloads': 'ダウンロード',
  'manage.downloadsLimited': '{count} 回 / 上限 {max} 回',
  'manage.downloadsUnlimited': '{count} 回(上限なし)',
  'manage.password': 'パスワード', // betterleaks:allow
  'manage.yes': 'あり',
  'manage.no': 'なし',
  'manage.shareLink': '共有リンク',
  'manage.history': '履歴',
  'manage.noHistory': '履歴はありません。',
  'manage.ipTitle': 'IP アドレスのハッシュ(元の IP は保存していません)',
  'manage.delete': '今すぐ削除する',
  'manage.deleting': '削除中…',
  'manage.confirmDelete': 'このファイルを今すぐ削除します。元に戻せません。よろしいですか?',
  'manage.status.deleted': '削除済み',
  'manage.status.pending': 'アップロード未完了',
  'manage.status.expired': '期限切れ',
  'manage.status.exhausted': '回数上限に到達',
  'manage.status.active': '公開中',
  'event.created': 'アップロード開始',
  'event.completed': 'アップロード完了',
  'event.download_issued': 'ダウンロード',
  'event.password_failed': 'パスワード失敗',
  'event.revoked': '削除(手動)',
  'event.deleted': '削除',

  'error.network': 'サーバーに接続できませんでした。通信環境を確認して、もう一度お試しください。',
  'error.storage': 'ストレージに接続できませんでした。通信環境を確認して、もう一度お試しください。',
  'error.uploadFailed': 'アップロードに失敗しました(HTTP {status})。',
  'error.not_found': 'このファイルは存在しません。リンクを確認してください。',
  'error.expired': 'このファイルは有効期限が切れています。',
  'error.exhausted': 'このファイルはダウンロード回数の上限に達しました。',
  'error.payload_too_large': 'ファイルサイズが上限を超えています。',
  'error.invalid_password': 'パスワードが違います。', // betterleaks:allow
  'error.locked': 'パスワードの失敗が続いたため、ロックされています。約 {minutes} 分後にもう一度お試しください。',
  'error.unauthorized': '管理リンクが正しくありません。',
  'error.invalid_request': '入力内容を確認してください。',
  'error.invalid_state': 'このファイルは現在の状態では操作できません。',
  'error.rate_limited': 'リクエストが多すぎます。しばらくしてからもう一度お試しください。',
  'error.internal': 'サーバーでエラーが発生しました。しばらくしてからもう一度お試しください。',
  'error.unknown': '予期しないエラーが発生しました。',
} as const;

export type Key = keyof typeof ja;

const en: Record<Key, string> = {
  'app.tagline': 'File handoff with an expiry and a download limit',
  'app.lang': '日本語',
  'common.loading': 'Loading…',
  'common.copy': 'Copy',
  'common.copied': 'Copied',
  'common.copyFailed': 'Could not copy. Please select the text and copy it manually.',
  'common.backToTop': 'Back to top',

  'upload.title': 'Send a file',
  'upload.file': 'File (up to {max})',
  'upload.choose': 'Choose a file',
  'upload.chooseOther': 'Choose another file',
  'upload.dropHint': 'or drop a file here',
  'upload.tooLarge': 'The file is larger than the limit ({max}).',
  'upload.expires': 'Expires after',
  'upload.limit': 'Limit the number of downloads',
  'upload.maxDownloads': 'Maximum downloads',
  'upload.password': 'Password (optional, 8–128 characters)', // betterleaks:allow
  'upload.passwordShort': 'The password must be at least 8 characters.',
  'upload.notify': 'E-mail me when it is downloaded (optional)',
  'upload.submit': 'Upload',
  'upload.cancel': 'Cancel',
  'upload.uploading': 'Uploading… {percent}%',
  'upload.uploadingDetail': '{loaded} / {total} ({speed}/s)',
  'upload.finishing': 'Finishing…',
  'upload.cancelled': 'The upload was cancelled.',
  'upload.doneTitle': 'Uploaded',
  'upload.shareLink': 'Share link (send this to the recipient)',
  'upload.manageLink': 'Manage link (keep this to yourself)',
  'upload.manageWarn': 'The manage link is shown only on this screen. Save it now if you need it.',
  'upload.openManage': 'Open the manage page',
  'upload.another': 'Send another file',
  'upload.expiresIn.1h': '1 hour',
  'upload.expiresIn.6h': '6 hours',
  'upload.expiresIn.24h': '24 hours',
  'upload.expiresIn.3d': '3 days',
  'upload.expiresIn.7d': '7 days',

  'download.title': 'A file is waiting for you',
  'download.protected': 'This file is protected by a password.',
  'download.expires': 'Expires: {date} ({relative})',
  'download.password': 'Password', // betterleaks:allow
  'download.submit': 'Download',
  'download.preparing': 'Preparing…',
  'download.started': 'The download has started. If nothing happens, press the button again.',
  'download.unavailable': 'This file cannot be downloaded',
  'download.retry': 'Reload',
  'download.unlocksIn': 'You can try again in {time}.',

  'manage.title': 'Manage',
  'manage.status': 'Status',
  'manage.expires': 'Expires',
  'manage.downloads': 'Downloads',
  'manage.downloadsLimited': '{count} of {max}',
  'manage.downloadsUnlimited': '{count} (no limit)',
  'manage.password': 'Password', // betterleaks:allow
  'manage.yes': 'Yes',
  'manage.no': 'No',
  'manage.shareLink': 'Share link',
  'manage.history': 'History',
  'manage.noHistory': 'No history yet.',
  'manage.ipTitle': 'Hash of the IP address (the address itself is not stored)',
  'manage.delete': 'Delete now',
  'manage.deleting': 'Deleting…',
  'manage.confirmDelete': 'This deletes the file right now and cannot be undone. Continue?',
  'manage.status.deleted': 'Deleted',
  'manage.status.pending': 'Upload not finished',
  'manage.status.expired': 'Expired',
  'manage.status.exhausted': 'Download limit reached',
  'manage.status.active': 'Available',
  'event.created': 'Upload started',
  'event.completed': 'Upload finished',
  'event.download_issued': 'Downloaded',
  'event.password_failed': 'Wrong password',
  'event.revoked': 'Deleted (manually)',
  'event.deleted': 'Deleted',

  'error.network': 'Could not reach the server. Check your connection and try again.',
  'error.storage': 'Could not reach the storage service. Check your connection and try again.',
  'error.uploadFailed': 'The upload failed (HTTP {status}).',
  'error.not_found': 'This file does not exist. Please check the link.',
  'error.expired': 'This file has expired.',
  'error.exhausted': 'This file has reached its download limit.',
  'error.payload_too_large': 'The file is larger than the limit.',
  'error.invalid_password': 'Wrong password.', // betterleaks:allow
  'error.locked': 'Too many wrong passwords. Please try again in about {minutes} min.',
  'error.unauthorized': 'The manage link is not valid.',
  'error.invalid_request': 'Please check what you entered.',
  'error.invalid_state': 'This file cannot be changed in its current state.',
  'error.rate_limited': 'Too many requests. Please try again in a moment.',
  'error.internal': 'Something went wrong on the server. Please try again later.',
  'error.unknown': 'An unexpected error occurred.',
};

const dictionaries: Record<Locale, Record<Key, string>> = { ja, en };

export type Locale = 'ja' | 'en';

const STORAGE_KEY = 'okuru.locale';

function initialLocale(): Locale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY);
    if (saved === 'ja' || saved === 'en') return saved;
  } catch {
    // ストレージが使えない場合がある(プライベートモード)ため、そのまま続行する
  }
  return navigator.language.toLowerCase().startsWith('ja') ? 'ja' : 'en';
}

const state = $state({ locale: initialLocale() });

export const getLocale = (): Locale => state.locale;

export function setLocale(l: Locale) {
  state.locale = l;
  document.documentElement.lang = l;
  try {
    localStorage.setItem(STORAGE_KEY, l);
  } catch {
    // 無視する
  }
}

export const toggleLocale = () => setLocale(state.locale === 'ja' ? 'en' : 'ja');

document.documentElement.lang = state.locale;

/** キーを翻訳する。`{name}` のプレースホルダは vars の値で置換する。 */
export function t(key: Key, vars?: Record<string, string | number>): string {
  const text = dictionaries[state.locale][key];
  if (!vars) return text;
  return text.replace(/\{(\w+)\}/g, (m, name: string) => (name in vars ? String(vars[name]) : m));
}

export function formatDateTime(iso: string): string {
  return new Intl.DateTimeFormat(state.locale === 'ja' ? 'ja-JP' : 'en-GB', {
    dateStyle: 'medium',
    timeStyle: 'short',
  }).format(Date.parse(iso));
}

/** "in 3 hours" / "3時間後" のような表記。負の値は過去として扱う。 */
export function relativeTime(iso: string, now = Date.now()): string {
  const seconds = Math.round((Date.parse(iso) - now) / 1000);
  const rtf = new Intl.RelativeTimeFormat(state.locale, { numeric: 'auto' });
  const abs = Math.abs(seconds);
  if (abs < 60) return rtf.format(seconds, 'second');
  if (abs < 3600) return rtf.format(Math.round(seconds / 60), 'minute');
  if (abs < 86400) return rtf.format(Math.round(seconds / 3600), 'hour');
  return rtf.format(Math.round(seconds / 86400), 'day');
}

/** "1m 30s" 形式の時間表記。ロックのカウントダウン用。 */
export function formatDuration(totalSeconds: number): string {
  const s = Math.max(0, Math.ceil(totalSeconds));
  const m = Math.floor(s / 60);
  const rest = s % 60;
  return m > 0 ? `${m}:${String(rest).padStart(2, '0')}` : `${rest}s`;
}

const KNOWN_API_CODES = new Set([
  'not_found',
  'expired',
  'exhausted',
  'payload_too_large',
  'invalid_password',
  'locked',
  'unauthorized',
  'invalid_request',
  'invalid_state',
  'rate_limited',
  'internal',
]);

/** API クライアントが投げたあらゆるエラーに対する、ユーザー向けメッセージ。 */
export function errorMessage(err: unknown): string {
  if (!(err instanceof ApiError)) return t('error.unknown');
  switch (err.code) {
    case 'network':
      return t('error.network');
    case 'storage_network':
      return t('error.storage');
    case 'upload_failed':
      return t('error.uploadFailed', { status: err.status });
    case 'locked':
      return t('error.locked', { minutes: Math.max(1, Math.ceil((err.retryAfter ?? 0) / 60)) });
    default:
      return KNOWN_API_CODES.has(err.code) ? t(`error.${err.code}` as Key) : t('error.unknown');
  }
}
