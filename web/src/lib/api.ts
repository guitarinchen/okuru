// docs/api.md の薄いクライアント。パスはすべて同一オリジン(/api)で、vite.config.ts を参照。

export class ApiError extends Error {
  constructor(
    public readonly status: number,
    public readonly code: string,
    message: string,
    /** ロックが解除されるまでの秒数(code が "locked" の場合)。 */
    public readonly retryAfter?: number,
  ) {
    super(message);
  }
}

export interface CreateUploadRequest {
  filename: string;
  size: number;
  contentType?: string;
  expiresIn?: number;
  maxDownloads?: number | null;
  password?: string;
  notifyTarget?: string;
}

export interface CreateUploadResponse {
  id: string;
  shareUrl: string;
  manageToken: string;
  manageUrl: string;
  upload: {
    method: 'PUT';
    url: string;
    headers: Record<string, string>;
    expiresIn: number;
  };
}

export interface FileInfo {
  id: string;
  requiresPassword: boolean;
  filename?: string;
  size?: number;
  expiresAt: string;
}

export interface DownloadResponse {
  url: string;
  filename: string;
  size: number;
  expiresIn: number;
}

export type EventType = 'created' | 'completed' | 'download_issued' | 'password_failed' | 'revoked' | 'deleted';

export interface HistoryEvent {
  type: EventType;
  at: string;
  ipHash?: string;
  userAgent?: string;
}

export interface ManageResponse {
  id: string;
  status: 'pending' | 'active' | 'deleted';
  filename: string;
  size: number;
  expiresAt: string;
  maxDownloads?: number;
  downloadCount: number;
  requiresPassword: boolean;
  events: HistoryEvent[];
}

async function request<T>(method: string, path: string, init?: { body?: unknown; token?: string }): Promise<T> {
  const headers: Record<string, string> = {};
  if (init?.body !== undefined) headers['Content-Type'] = 'application/json';
  if (init?.token) headers['Authorization'] = `Bearer ${init.token}`;

  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers,
      body: init?.body === undefined ? undefined : JSON.stringify(init.body),
    });
  } catch {
    throw new ApiError(0, 'network', 'サーバーに接続できませんでした');
  }

  if (!res.ok) {
    const data = (await res.json().catch(() => null)) as {
      error?: { code?: string; message?: string; retryAfter?: number };
    } | null;
    throw new ApiError(
      res.status,
      data?.error?.code ?? 'internal',
      data?.error?.message ?? res.statusText,
      data?.error?.retryAfter,
    );
  }
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export const createUpload = (req: CreateUploadRequest) =>
  request<CreateUploadResponse>('POST', '/api/uploads', { body: req });

export const completeUpload = (id: string, manageToken: string) =>
  request<{ id: string; status: string; expiresAt: string }>(
    'POST',
    `/api/uploads/${encodeURIComponent(id)}/complete`,
    {
      token: manageToken,
    },
  );

export const getFile = (id: string) => request<FileInfo>('GET', `/api/files/${encodeURIComponent(id)}`);

export const issueDownload = (id: string, password?: string) =>
  request<DownloadResponse>('POST', `/api/files/${encodeURIComponent(id)}/download`, {
    body: password ? { password } : {},
  });

export const getManage = (id: string, manageToken: string) =>
  request<ManageResponse>('GET', `/api/files/${encodeURIComponent(id)}/manage`, { token: manageToken });

export const revokeFile = (id: string, manageToken: string) =>
  request<void>('DELETE', `/api/files/${encodeURIComponent(id)}`, { token: manageToken });

/**
 * PUT the file straight to S3 with a presigned URL, reporting progress.
 * XMLHttpRequest is used because fetch cannot report upload progress.
 * Content-Length is signed by the server and set by the browser; do not set it here.
 */
export function putToS3(
  upload: CreateUploadResponse['upload'],
  file: File,
  onProgress: (ratio: number) => void,
): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open(upload.method, upload.url);
    for (const [k, v] of Object.entries(upload.headers)) {
      if (k.toLowerCase() !== 'content-length') xhr.setRequestHeader(k, v);
    }
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(e.loaded / e.total);
    };
    xhr.onload = () =>
      xhr.status >= 200 && xhr.status < 300
        ? resolve()
        : reject(new ApiError(xhr.status, 'upload_failed', `アップロードに失敗しました (HTTP ${xhr.status})`));
    xhr.onerror = () => reject(new ApiError(0, 'network', 'ストレージに接続できませんでした'));
    xhr.send(file);
  });
}

export function formatBytes(n: number): string {
  const units = ['B', 'KB', 'MB', 'GB'];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`;
}

export function formatDateTime(iso: string): string {
  return new Date(iso).toLocaleString('ja-JP');
}

export function messageFor(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'not_found':
        return 'このファイルは存在しません。リンクを確認してください。';
      case 'expired':
        return 'このファイルは有効期限が切れています。';
      case 'exhausted':
        return 'このファイルはダウンロード回数の上限に達しました。';
      case 'payload_too_large':
        return 'ファイルサイズが上限を超えています。';
      case 'invalid_password':
        return 'パスワードが違います。';
      case 'locked': {
        const minutes = Math.max(1, Math.ceil((err.retryAfter ?? 0) / 60));
        return `パスワードの失敗が続いたため、ロックされています。約 ${minutes} 分後にもう一度お試しください。`;
      }
      case 'unauthorized':
        return '管理リンクが正しくありません。';
      default:
        return err.message;
    }
  }
  return '予期しないエラーが発生しました。';
}
