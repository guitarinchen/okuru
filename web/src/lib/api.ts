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
    throw new ApiError(0, 'network', 'network error');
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
 * presigned URL を使ってファイルを S3 に直接 PUT し、進捗を通知する。
 * fetch ではアップロード進捗を取れないため XMLHttpRequest を使う。
 * Content-Length はサーバーが署名し、ブラウザが設定する。ここでは設定しない。
 * signal を abort すると、ApiError の code "aborted" で reject する。
 */
export function putToS3(
  upload: CreateUploadResponse['upload'],
  file: File,
  onProgress: (loaded: number, total: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open(upload.method, upload.url);
    for (const [k, v] of Object.entries(upload.headers)) {
      if (k.toLowerCase() !== 'content-length') xhr.setRequestHeader(k, v);
    }
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(e.loaded, e.total);
    };
    xhr.onload = () =>
      xhr.status >= 200 && xhr.status < 300
        ? resolve()
        : reject(new ApiError(xhr.status, 'upload_failed', `upload failed (HTTP ${xhr.status})`));
    xhr.onerror = () => reject(new ApiError(0, 'storage_network', 'storage unreachable'));
    xhr.onabort = () => reject(new ApiError(0, 'aborted', 'aborted'));
    if (signal) {
      if (signal.aborted) return reject(new ApiError(0, 'aborted', 'aborted'));
      signal.addEventListener('abort', () => xhr.abort(), { once: true });
    }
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
