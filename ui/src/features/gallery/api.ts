import { apiFetch } from "@/api/client";

export type MediaType = "photo" | "video";
export type ThumbStatus = "pending" | "ready" | "failed" | "skipped";

export type GalleryMediaItem = {
  fileId: string;
  name: string;
  mimeType: string;
  size: number;
  mediaType: MediaType;
  takenAt: string;
  modTime: string;
  width?: number;
  height?: number;
  durationMs?: number;
  cameraMake?: string;
  cameraModel?: string;
  latitude?: number;
  longitude?: number;
  locationCity?: string;
  locationRegion?: string;
  locationCountry?: string;
  archived?: boolean;
  bookmarked: boolean;
  thumbStatus: ThumbStatus;
  generation: number;
};

export type TimelineResponse = {
  items: GalleryMediaItem[];
  nextCursor?: string;
};

export type TimeBucket = {
  bucket: string;
  year: number;
  month: number;
  count: number;
};

export type GalleryStats = {
  totalPhotos: number;
  totalVideos: number;
  totalAlbums: number;
  pendingIndex: number;
  ffmpegReady: boolean;
};

export type GalleryAlbum = {
  id: string;
  title: string;
  description: string;
  coverFileId?: string;
  coverName?: string;
  coverType?: MediaType;
  itemCount: number;
  earliestAt?: string;
  latestAt?: string;
  createdAt: string;
  updatedAt: string;
};

export type TelegramDialog = {
  chatId: number;
  chatType: "chat" | "supergroup" | "channel" | "saved";
  title: string;
  username?: string;
  importedCount: number;
};

export type ImportStatus = {
  jobId?: string;
  chatId?: number;
  chatType?: string;
  chatTitle?: string;
  status: "idle" | "running" | "completed" | "cancelled" | "failed";
  scanned: number;
  imported: number;
  skipped: number;
  failed: number;
  lastError?: string;
  albumId?: string;
  startedAt?: string;
  finishedAt?: string;
};

export type AlbumShare = {
  id: string;
  albumId: string;
  token: string;
  requiresPassword: boolean;
  allowDownload: boolean;
  expiresAt?: string;
  createdAt: string;
};

export type PublicAlbumResponse = {
  token: string;
  title: string;
  description: string;
  allowDownload: boolean;
  requiresPassword: boolean;
  unlocked: boolean;
  expiresAt?: string;
  itemCount: number;
  items: GalleryMediaItem[];
};

export type TunnelStatus = {
  running: boolean;
  mode: "none" | "quick" | "token";
  tunnelUrl?: string;
  startedAt?: string;
  lastError?: string;
  cloudflaredInstalled: boolean;
  cloudflaredBin?: string;
  detectedPublicUrl?: string;
  detectedProxy: "direct-local" | "traefik" | "cloudflare" | "reverse-proxy" | "direct-public";
  requestHost?: string;
  requestScheme?: string;
  customPublicUrl?: string;
  effectivePublicUrl: string;
  allowedUsersLocked: boolean;
  allowedUsersCount: number;
};

export type AlbumSuggestion = {
  clusterKey: string;
  suggestedTitle: string;
  locationLabel?: string;
  startDate: string;
  endDate: string;
  photoCount: number;
  videoCount: number;
  totalCount: number;
  fileIds: string[];
  previewItems: GalleryMediaItem[];
};

export type PlaceSummary = {
  city: string;
  region?: string;
  country?: string;
  itemCount: number;
  coverFileId?: string;
  coverName?: string;
  coverType?: MediaType;
  latitude?: number;
  longitude?: number;
  latestAt: string;
};

export type CameraSummary = {
  make?: string;
  model: string;
  itemCount: number;
};

export type MemoryGroup = {
  key: string;
  title: string;
  subtitle: string;
  yearsAgo: number;
  itemCount: number;
  items: GalleryMediaItem[];
};

export type DuplicateGroup = {
  key: string;
  reason: "exact_hash" | "name_size";
  size: number;
  savingsBytes: number;
  items: GalleryMediaItem[];
};

export type TimelineParams = {
  cursor?: string;
  limit?: number;
  mediaType?: "all" | "photo" | "video";
  bookmarked?: boolean;
  archived?: boolean;
  bucket?: string;
  place?: string;
  camera?: string;
  albumId?: string;
  q?: string;
};

async function jsonRequest<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await apiFetch(path, {
    ...init,
    headers: {
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...init?.headers,
    },
  });
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export function fetchTimeline(params: TimelineParams): Promise<TimelineResponse> {
  const sp = new URLSearchParams();
  if (params.cursor) sp.set("cursor", params.cursor);
  if (params.limit) sp.set("limit", String(params.limit));
  if (params.mediaType && params.mediaType !== "all") sp.set("mediaType", params.mediaType);
  if (params.bookmarked) sp.set("bookmarked", "true");
  if (params.archived) sp.set("archived", "true");
  if (params.bucket) sp.set("bucket", params.bucket);
  if (params.place) sp.set("place", params.place);
  if (params.camera) sp.set("camera", params.camera);
  if (params.albumId) sp.set("albumId", params.albumId);
  if (params.q?.trim()) sp.set("q", params.q.trim());
  const qs = sp.toString();
  return jsonRequest<TimelineResponse>(`/v1/gallery/timeline${qs ? `?${qs}` : ""}`);
}

export async function fetchBuckets(params: {
  mediaType?: "all" | "photo" | "video";
  bookmarked?: boolean;
  albumId?: string;
}): Promise<TimeBucket[]> {
  const sp = new URLSearchParams();
  if (params.mediaType && params.mediaType !== "all") sp.set("mediaType", params.mediaType);
  if (params.bookmarked) sp.set("bookmarked", "true");
  if (params.albumId) sp.set("albumId", params.albumId);
  const qs = sp.toString();
  const data = await jsonRequest<{ buckets: TimeBucket[] }>(
    `/v1/gallery/buckets${qs ? `?${qs}` : ""}`,
  );
  return data.buckets ?? [];
}

export function fetchGalleryStats(): Promise<GalleryStats> {
  return jsonRequest<GalleryStats>("/v1/gallery/stats");
}

export function triggerGalleryIndex(
  rescan = false,
): Promise<{ seeded: number; rescanned?: number; queued: boolean }> {
  return jsonRequest(`/v1/gallery/index${rescan ? "?rescan=true" : ""}`, { method: "POST" });
}

export async function listAlbums(): Promise<GalleryAlbum[]> {
  const data = await jsonRequest<{ items: GalleryAlbum[] }>("/v1/gallery/albums");
  return data.items ?? [];
}

export function getAlbum(albumId: string): Promise<GalleryAlbum> {
  return jsonRequest<GalleryAlbum>(`/v1/gallery/albums/${encodeURIComponent(albumId)}`);
}

export function createAlbum(title: string, description = ""): Promise<GalleryAlbum> {
  return jsonRequest<GalleryAlbum>("/v1/gallery/albums", {
    method: "POST",
    body: JSON.stringify({ title, description }),
  });
}

export function updateAlbum(
  albumId: string,
  patch: { title?: string; description?: string; coverFileId?: string },
): Promise<GalleryAlbum> {
  return jsonRequest<GalleryAlbum>(`/v1/gallery/albums/${encodeURIComponent(albumId)}`, {
    method: "PATCH",
    body: JSON.stringify(patch),
  });
}

export function deleteAlbum(albumId: string): Promise<void> {
  return jsonRequest<void>(`/v1/gallery/albums/${encodeURIComponent(albumId)}`, {
    method: "DELETE",
  });
}

export function addAlbumItems(albumId: string, fileIds: string[]): Promise<{ added: number }> {
  return jsonRequest<{ added: number }>(
    `/v1/gallery/albums/${encodeURIComponent(albumId)}/items`,
    {
      method: "POST",
      body: JSON.stringify({ fileIds }),
    },
  );
}

export function removeAlbumItems(albumId: string, fileIds: string[]): Promise<{ removed: number }> {
  return jsonRequest<{ removed: number }>(
    `/v1/gallery/albums/${encodeURIComponent(albumId)}/items`,
    {
      method: "DELETE",
      body: JSON.stringify({ fileIds }),
    },
  );
}

export async function listTelegramDialogs(): Promise<TelegramDialog[]> {
  const data = await jsonRequest<{ items: TelegramDialog[] }>("/v1/gallery/import/dialogs");
  return data.items ?? [];
}

export function startTelegramImport(payload: {
  chatId: number;
  chatType: TelegramDialog["chatType"];
  folderName?: string;
  albumTitle?: string;
  limit?: number;
  includePhotos?: boolean;
  includeVideos?: boolean;
}): Promise<ImportStatus> {
  return jsonRequest<ImportStatus>("/v1/gallery/import/start", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function fetchImportStatus(): Promise<ImportStatus> {
  return jsonRequest<ImportStatus>("/v1/gallery/import/status");
}

export function cancelTelegramImport(): Promise<{ cancelled: boolean }> {
  return jsonRequest<{ cancelled: boolean }>("/v1/gallery/import/cancel", {
    method: "POST",
  });
}

// --- Album Public Sharing ---

export async function listAlbumShares(albumId: string): Promise<AlbumShare[]> {
  const data = await jsonRequest<{ items: AlbumShare[] }>(
    `/v1/gallery/albums/${encodeURIComponent(albumId)}/shares`,
  );
  return data.items ?? [];
}

export function createAlbumShare(
  albumId: string,
  payload: { password?: string; allowDownload?: boolean; expiresInHours?: number },
): Promise<AlbumShare> {
  return jsonRequest<AlbumShare>(`/v1/gallery/albums/${encodeURIComponent(albumId)}/shares`, {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function revokeAlbumShare(shareId: string): Promise<void> {
  return jsonRequest<void>(`/v1/gallery/albums/shares/${encodeURIComponent(shareId)}`, {
    method: "DELETE",
  });
}

export function fetchPublicAlbum(token: string): Promise<PublicAlbumResponse> {
  return jsonRequest<PublicAlbumResponse>(
    `/v1/gallery/public/albums/${encodeURIComponent(token)}`,
  );
}

export function unlockPublicAlbum(token: string, password: string): Promise<{ unlocked: boolean }> {
  return jsonRequest<{ unlocked: boolean }>(
    `/v1/gallery/public/albums/${encodeURIComponent(token)}/unlock`,
    {
      method: "POST",
      body: JSON.stringify({ password }),
    },
  );
}

export function publicAlbumThumbUrl(token: string, fileId: string, width = 480): string {
  return `/api/v1/gallery/public/albums/${encodeURIComponent(token)}/items/${encodeURIComponent(fileId)}/thumb?w=${width}`;
}

export function publicAlbumContentUrl(token: string, fileId: string, download = false): string {
  const base = `/api/v1/gallery/public/albums/${encodeURIComponent(token)}/items/${encodeURIComponent(fileId)}/content`;
  return download ? `${base}?download=1` : base;
}

// --- Tunnel & Reverse Proxy Auto-Detect ---

export function fetchTunnelStatus(): Promise<TunnelStatus> {
  return jsonRequest<TunnelStatus>("/v1/gallery/tunnel/status");
}

export function startTunnel(payload: {
  mode: "quick" | "token";
  token?: string;
  publicUrl?: string;
}): Promise<TunnelStatus> {
  return jsonRequest<TunnelStatus>("/v1/gallery/tunnel/start", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function stopTunnel(): Promise<TunnelStatus> {
  return jsonRequest<TunnelStatus>("/v1/gallery/tunnel/stop", { method: "POST" });
}

export function setCustomPublicUrl(publicUrl: string): Promise<TunnelStatus> {
  return jsonRequest<TunnelStatus>("/v1/gallery/tunnel/public-url", {
    method: "POST",
    body: JSON.stringify({ publicUrl }),
  });
}

// --- Smart Immich Features: Suggestions, Places, Cameras, Memories, Duplicates, Archive ---

export async function fetchSuggestedAlbums(): Promise<AlbumSuggestion[]> {
  const data = await jsonRequest<{ items: AlbumSuggestion[] }>("/v1/gallery/suggestions");
  return data.items ?? [];
}

export function acceptAlbumSuggestion(payload: {
  title: string;
  description?: string;
  fileIds: string[];
}): Promise<GalleryAlbum> {
  return jsonRequest<GalleryAlbum>("/v1/gallery/suggestions/accept", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function dismissAlbumSuggestion(clusterKey: string): Promise<void> {
  return jsonRequest<void>("/v1/gallery/suggestions/dismiss", {
    method: "POST",
    body: JSON.stringify({ clusterKey }),
  });
}

export async function fetchPlaces(): Promise<PlaceSummary[]> {
  const data = await jsonRequest<{ items: PlaceSummary[] }>("/v1/gallery/places");
  return data.items ?? [];
}

export async function fetchCameras(): Promise<CameraSummary[]> {
  const data = await jsonRequest<{ items: CameraSummary[] }>("/v1/gallery/cameras");
  return data.items ?? [];
}

export async function fetchMemories(): Promise<MemoryGroup[]> {
  const data = await jsonRequest<{ items: MemoryGroup[] }>("/v1/gallery/memories");
  return data.items ?? [];
}

export async function fetchDuplicates(): Promise<DuplicateGroup[]> {
  const data = await jsonRequest<{ items: DuplicateGroup[] }>("/v1/gallery/duplicates");
  return data.items ?? [];
}

export function setArchivedFiles(fileIds: string[], archived: boolean): Promise<{ updated: number }> {
  return jsonRequest<{ updated: number }>("/v1/gallery/archive", {
    method: "POST",
    body: JSON.stringify({ fileIds, archived }),
  });
}

export type UploadDuplicateMatch = {
  index: number;
  name: string;
  size: number;
  existingFileId: string;
  existingName: string;
  existingDate: string;
};

export async function checkUploadDuplicates(files: File[]): Promise<UploadDuplicateMatch[]> {
  if (files.length === 0) return [];
  const data = await jsonRequest<{ duplicates: UploadDuplicateMatch[] }>(
    "/v1/gallery/uploads/check-duplicates",
    {
      method: "POST",
      body: JSON.stringify({
        files: files.map((file, index) => ({
          index,
          name: file.name,
          size: file.size,
        })),
      }),
    },
  );
  return data.duplicates ?? [];
}

export function mediaOriginalUrl(
  item: Pick<GalleryMediaItem, "fileId" | "name">,
  download = false,
): string {
  const base = `/api/v1/files/${encodeURIComponent(item.fileId)}/content/${encodeURIComponent(item.name)}`;
  return download ? `${base}?download=1` : base;
}

export function mediaThumbUrl(
  item: Pick<GalleryMediaItem, "fileId" | "name" | "mediaType" | "generation">,
  width = 360,
): string {
  if (item.mediaType === "video") {
    return `/api/v1/gallery/${encodeURIComponent(item.fileId)}/thumb?v=${item.generation}`;
  }
  return `/api/v1/files/${encodeURIComponent(item.fileId)}/content/${encodeURIComponent(item.name)}?w=${width}&q=80&v=${item.generation}`;
}

export function formatDuration(ms?: number): string {
  if (!ms || ms <= 0) return "";
  const totalSeconds = Math.floor(ms / 1000);
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  if (hours > 0) {
    return `${hours}:${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
  }
  return `${minutes}:${String(seconds).padStart(2, "0")}`;
}

export function formatDayHeading(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const now = new Date();
  const sameDay = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate();
  if (sameDay(d, now)) return "Today";
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (sameDay(d, yesterday)) return "Yesterday";
  return new Intl.DateTimeFormat(undefined, {
    weekday: "short",
    day: "numeric",
    month: "short",
    year: d.getFullYear() === now.getFullYear() ? undefined : "numeric",
  }).format(d);
}

export function formatBucketLabel(bucket: string): string {
  const [y, m] = bucket.split("-").map(Number);
  if (!y || !m) return bucket;
  const d = new Date(Date.UTC(y, m - 1, 1));
  return new Intl.DateTimeFormat(undefined, { month: "short", year: "numeric" }).format(d);
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val >= 10 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}
