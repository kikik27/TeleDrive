import { hashKey } from "@tanstack/react-query";
import { create } from "zustand";
import { apiFetch } from "@/api/client";
import { invalidResponse, normalizeApiError, userMessage } from "@/api/errors";
import type { FileEntry, UploadPart, UploadSession, UserPreferences } from "@/api/types";
import { newClientId } from "@/features/shared/client-id";
import { newIdempotencyKey } from "@/features/shared/idempotency";
import { getQueryClient } from "@/lib/queryClient";
import { preferencesQueryKey, preferencesQueryOptions } from "@/lib/preferences";

export type UploadTaskStatus =
  | "queued"
  | "running"
  | "paused"
  | "failed"
  | "completed"
  | "cancelled";
export type UploadTask = {
  id: string;
  batchId: string;
  batchName: string;
  name: string;
  size: number;
  mimeType: string;
  modTime: number;
  parentId?: string;
  albumId?: string;
  path: string;
  relativePath: string;
  status: UploadTaskStatus;
  progress: number;
  uploadedBytes: number;
  uploadId?: string;
  partSize?: number;
  fileId?: string;
  error?: string;
  createdAt: number;
};

// UploadItem is a file to upload, together with the path it should take inside
// the target directory. A folder picker sets webkitRelativePath on every file,
// but a dropped folder carries no such path, so a caller that walks a drop
// passes the path explicitly.
export type UploadItem = { file: File; relativePath: string };

// UploadSource is either a plain File, whose path comes from webkitRelativePath,
// or an UploadItem that names the path itself.
export type UploadSource = File | UploadItem;

type UploadState = {
  tasks: UploadTask[];
  enqueue: (sources: UploadSource[], parentId?: string, path?: string, albumId?: string) => void;
  retry: (taskId: string) => void;
  retryAllFailed: () => void;
  resumeWithFile: (taskId: string, file: File) => void;
  pause: (taskId: string) => void;
  cancel: (taskId: string) => Promise<void>;
  remove: (taskId: string) => void;
  clearCompleted: () => void;
  patchTask: (taskId: string, patch: Partial<UploadTask>) => void;
};

const legacyStorageKey = "teldrive.uploads.v3";
const storageKey = "teldrive.gallery.uploads.v1";
const files = new Map<string, File>();
const controllers = new Map<string, AbortController>();
const folderResolutions = new Map<string, Promise<string>>();
let active = 0;

export function hasUploadFile(taskId: string) {
  return files.has(taskId);
}

function loadPersistedTasks(): UploadTask[] {
  try {
    localStorage.removeItem(legacyStorageKey);
    const raw = localStorage.getItem(storageKey);
    if (!raw) return [];
    const parsed = JSON.parse(raw) as UploadTask[];
    if (!Array.isArray(parsed)) return [];
    return parsed.slice(-100).map((task) => {
      if (task.status === "running" || task.status === "queued") {
        return {
          ...task,
          status: "paused" as const,
          error: "Interrupted by page reload — click Resume to re-select this file and continue.",
        };
      }
      return task;
    });
  } catch {
    return [];
  }
}

function persistTasks(tasks: UploadTask[]) {
  try {
    const trimmed = tasks.slice(-100);
    if (trimmed.length === 0) localStorage.removeItem(storageKey);
    else localStorage.setItem(storageKey, JSON.stringify(trimmed));
  } catch {
    // Ignore storage quota or hardened browser contexts.
  }
}

if (typeof window !== "undefined") {
  window.addEventListener("beforeunload", (event) => {
    const hasActive = useUploadStore
      .getState()
      .tasks.some((t) => t.status === "running" || t.status === "queued");
    if (!hasActive) return;
    event.preventDefault();
    event.returnValue = "";
  });
}

function normalizeUploadSource(source: UploadSource): UploadItem {
  if ("file" in source) return source;
  return { file: source, relativePath: source.webkitRelativePath || source.name };
}

export const useUploadStore = create<UploadState>((set, get) => ({
  tasks: loadPersistedTasks(),
  enqueue(input, parentId, path = "/", albumId) {
    const batchId = newClientId();
    const sources = input.map(normalizeUploadSource);
    const relativePaths = sources.map((source) => source.relativePath);
    const rootNames = new Set(relativePaths.map((relativePath) => relativePath.split("/")[0]));
    const isDirectory = relativePaths.some((relativePath) => relativePath.includes("/"));
    const batchName =
      isDirectory && rootNames.size === 1
        ? relativePaths[0].split("/")[0]
        : `${sources.length} ${sources.length === 1 ? "file" : "files"}`;
    const added = sources.map<UploadTask>(({ file, relativePath }) => {
      const id = newClientId();
      files.set(id, file);
      return {
        id,
        batchId,
        batchName,
        name: file.name,
        size: file.size,
        mimeType: file.type || "application/octet-stream",
        modTime: file.lastModified,
        parentId,
        albumId,
        path,
        relativePath,
        status: "queued",
        progress: 0,
        uploadedBytes: 0,
        createdAt: Date.now(),
      };
    });
    const tasks = [...get().tasks, ...added];
    set({ tasks });
    persistTasks(tasks);
    queueMicrotask(schedule);
  },
  retry(taskId) {
    if (!files.has(taskId)) {
      get().patchTask(taskId, {
        status: "paused",
        error: "Click Resume again to re-select this file and continue from saved parts.",
      });
      return;
    }
    get().patchTask(taskId, { status: "queued", error: undefined });
    queueMicrotask(schedule);
  },
  retryAllFailed() {
    let retried = false;
    const tasks = get().tasks.map((item) => {
      if ((item.status === "failed" || item.status === "paused") && files.has(item.id)) {
        retried = true;
        return { ...item, status: "queued" as const, error: undefined };
      }
      return item;
    });
    if (retried) {
      set({ tasks });
      persistTasks(tasks);
      queueMicrotask(schedule);
    }
  },
  resumeWithFile(taskId, file) {
    const task = get().tasks.find((item) => item.id === taskId);
    if (!task) return;
    // If file size differs from the original session, start a fresh session cleanly.
    const sameFile = file.size === task.size;
    files.set(taskId, file);
    get().patchTask(taskId, {
      name: file.name,
      size: file.size,
      mimeType: file.type || task.mimeType,
      modTime: file.lastModified,
      uploadId: sameFile ? task.uploadId : undefined,
      uploadedBytes: sameFile ? task.uploadedBytes : 0,
      progress: sameFile ? task.progress : 0,
      status: "queued",
      error: undefined,
    });
    queueMicrotask(schedule);
  },
  pause(taskId) {
    controllers.get(taskId)?.abort();
    get().patchTask(taskId, { status: "paused", error: undefined });
  },
  async cancel(taskId) {
    controllers.get(taskId)?.abort();
    const task = get().tasks.find((item) => item.id === taskId);
    if (task?.uploadId)
      await apiFetch(`/v1/uploads/${encodeURIComponent(task.uploadId)}`, {
        method: "DELETE",
      }).catch(() => undefined);
    files.delete(taskId);
    get().patchTask(taskId, { status: "cancelled", error: undefined });
  },
  remove(taskId) {
    files.delete(taskId);
    const tasks = get().tasks.filter((item) => item.id !== taskId);
    set({ tasks });
    persistTasks(tasks);
  },
  clearCompleted() {
    const current = get().tasks;
    const kept: UploadTask[] = [];
    for (const item of current) {
      if (item.status === "running" || item.status === "queued") {
        kept.push(item);
      } else {
        files.delete(item.id);
      }
    }
    set({ tasks: kept });
    persistTasks(kept);
  },
  patchTask(taskId, patch) {
    const tasks = get().tasks.map((item) => (item.id === taskId ? { ...item, ...patch } : item));
    set({ tasks });
    persistTasks(tasks);
  },
}));

async function jsonRequest<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await apiFetch(path, init);
  return response.json() as Promise<T>;
}

async function listStoredParts(uploadId: string, signal: AbortSignal) {
  let cursor: string | undefined;
  const result: UploadPart[] = [];
  do {
    const query = new URLSearchParams({ limit: "200" });
    if (cursor) query.set("cursor", cursor);
    const page = await jsonRequest<{ items: UploadPart[]; nextCursor?: string }>(
      `/v1/uploads/${encodeURIComponent(uploadId)}/parts?${query}`,
      { signal },
    );
    result.push(...page.items);
    cursor = page.nextCursor || undefined;
  } while (cursor);
  return result.filter((part) => part.state === "stored");
}

async function getOrCreateSession(task: UploadTask, signal: AbortSignal): Promise<UploadSession> {
  if (task.uploadId) {
    try {
      const existing = await jsonRequest<UploadSession>(
        `/v1/uploads/${encodeURIComponent(task.uploadId)}`,
        { signal },
      );
      if (!validUploadSession(existing))
        throw invalidResponse("The upload session response is malformed.");
      return existing;
    } catch (error) {
      if (![404, 410].includes(normalizeApiError(error).status)) throw error;
    }
  }
  const { uploads } = await getQueryClient().ensureQueryData(preferencesQueryOptions());
  const parentId = await resolveTaskParent(task, signal);
  const created = await jsonRequest<UploadSession>("/v1/uploads", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "Idempotency-Key": newIdempotencyKey(),
    },
    body: JSON.stringify({
      parentId,
      name: task.name,
      size: task.size,
      mimeType: task.mimeType,
      modTime: new Date(task.modTime).toISOString(),
      encryption: uploads.encryption,
      conflictPolicy: uploads.conflictPolicy,
      preferredPartSize: uploads.preferredPartSize,
    }),
    signal,
  });
  if (!validUploadSession(created))
    throw invalidResponse("The upload session response is malformed.");
  return created;
}

function escapeRegex(value: string) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

async function findExistingFolder(name: string, parentId: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({
    kind: "folder",
    search: `^${escapeRegex(name)}$`,
    searchType: "regex",
    sort: "name",
    order: "asc",
    limit: "2",
  });
  if (parentId) query.set("parentId", parentId);
  const result = await jsonRequest<{ items: FileEntry[] }>(`/v1/files?${query}`, { signal });
  return result.items.find((item) => item.kind === "folder");
}

async function createOrMergeFolder(
  name: string,
  parentId: string | undefined,
  signal: AbortSignal,
) {
  try {
    return await jsonRequest<FileEntry>("/v1/folders", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "Idempotency-Key": newIdempotencyKey(),
      },
      body: JSON.stringify({ parentId, name, conflictPolicy: "fail" }),
      signal,
    });
  } catch (error) {
    if (normalizeApiError(error).status !== 409) throw error;
    const existing = await findExistingFolder(name, parentId, signal);
    if (!existing) throw new Error(`"${name}" already exists and is not a folder.`);
    return existing;
  }
}

async function resolveTaskParent(task: UploadTask, signal: AbortSignal) {
  const segments = task.relativePath.split("/").filter(Boolean).slice(0, -1);
  if (segments.length === 0) return task.parentId;

  let parentId = task.parentId;
  let relativeFolderPath = "";
  for (const segment of segments) {
    relativeFolderPath = relativeFolderPath ? `${relativeFolderPath}/${segment}` : segment;
    const key = `${task.batchId}:${relativeFolderPath}`;
    let resolution = folderResolutions.get(key);
    if (!resolution) {
      const currentParentId = parentId;
      resolution = createOrMergeFolder(segment, currentParentId, signal).then(
        (folder) => folder.id,
      );
      folderResolutions.set(key, resolution);
    }
    try {
      parentId = await resolution;
    } catch (error) {
      folderResolutions.delete(key);
      throw error;
    }
  }
  return parentId;
}

function uploadPart(
  uploadId: string,
  partNo: number,
  body: Blob,
  signal: AbortSignal,
  onProgress: (uploadedBytes: number) => void,
) {
  return new Promise<void>((resolve, reject) => {
    const request = new XMLHttpRequest();
    const abort = () => request.abort();
    request.open("PUT", `/api/v1/uploads/${encodeURIComponent(uploadId)}/parts/${partNo}`);
    request.setRequestHeader("Content-Type", "application/octet-stream");
    request.upload.addEventListener("progress", (event) => {
      if (event.lengthComputable) onProgress(Math.min(event.loaded, body.size));
    });
    request.addEventListener("load", () => {
      signal.removeEventListener("abort", abort);
      if (request.status >= 200 && request.status < 300) {
        onProgress(body.size);
        resolve();
        return;
      }
      let responseBody: unknown;
      try {
        responseBody = JSON.parse(request.responseText);
      } catch {
        responseBody = undefined;
      }
      reject(
        normalizeApiError(
          responseBody,
          new Response(request.responseText, { status: request.status || 500 }),
        ),
      );
    });
    request.addEventListener("error", () => {
      signal.removeEventListener("abort", abort);
      reject(new Error("The upload part could not be transferred."));
    });
    request.addEventListener("abort", () => {
      signal.removeEventListener("abort", abort);
      reject(new DOMException("Upload paused", "AbortError"));
    });
    signal.addEventListener("abort", abort, { once: true });
    if (signal.aborted) {
      abort();
      return;
    }
    request.send(body);
  });
}

function validUploadSession(value: UploadSession) {
  return Boolean(
    value &&
      typeof value.id === "string" &&
      typeof value.partSize === "number" &&
      value.partSize > 0 &&
      typeof value.state === "string",
  );
}

async function runTask(taskId: string) {
  const store = useUploadStore.getState();
  const task = store.tasks.find((item) => item.id === taskId);
  const file = files.get(taskId);
  if (!task || !file) {
    if (task) {
      store.patchTask(taskId, {
        status: "failed",
        error: "The original file is no longer available. Start the upload again.",
      });
    }
    return;
  }
  const controller = new AbortController();
  controllers.set(taskId, controller);
  store.patchTask(taskId, { status: "running", error: undefined });
  try {
    const session = await getOrCreateSession(task, controller.signal);
    if (session.state === "completed") {
      files.delete(taskId);
      store.patchTask(taskId, {
        status: "completed",
        progress: 100,
        uploadedBytes: task.size,
        uploadId: session.id,
        fileId: session.fileId,
      });
      refreshUploadedFiles();
      return;
    }
    if (session.state !== "open") throw new Error(`Upload session is ${session.state}.`);
    store.patchTask(taskId, { uploadId: session.id, partSize: session.partSize });
    const storedParts = await listStoredParts(session.id, controller.signal);
    const stored = new Map(storedParts.map((part) => [part.partNo, part.plainSize]));
    let uploaded = [...stored.values()].reduce((sum, size) => sum + size, 0);
    store.patchTask(taskId, {
      uploadedBytes: uploaded,
      progress: task.size ? Math.round((uploaded / task.size) * 100) : 100,
    });
    const totalParts = task.size === 0 ? 0 : Math.ceil(task.size / session.partSize);
    for (let partNo = 1; partNo <= totalParts; partNo++) {
      if (controller.signal.aborted) throw new DOMException("Upload paused", "AbortError");
      if (stored.has(partNo)) continue;
      const start = (partNo - 1) * session.partSize;
      const end = Math.min(task.size, start + session.partSize);
      const blob = file.slice(start, end);
      const uploadedBeforePart = uploaded;
      await uploadPart(session.id, partNo, blob, controller.signal, (partUploadedBytes) => {
        const currentUploaded = uploadedBeforePart + partUploadedBytes;
        store.patchTask(taskId, {
          uploadedBytes: currentUploaded,
          progress: task.size ? Math.round((currentUploaded / task.size) * 100) : 100,
        });
      });
      uploaded = uploadedBeforePart + blob.size;
      store.patchTask(taskId, {
        uploadedBytes: uploaded,
        progress: task.size ? Math.round((uploaded / task.size) * 100) : 100,
      });
    }
    const completed = await jsonRequest<FileEntry>(
      `/v1/uploads/${encodeURIComponent(session.id)}/complete`,
      {
        method: "POST",
        headers: { "Idempotency-Key": newIdempotencyKey() },
        signal: controller.signal,
      },
    );
    if (task.albumId) {
      await apiFetch(`/v1/gallery/albums/${encodeURIComponent(task.albumId)}/items`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ fileIds: [completed.id] }),
      }).catch(() => undefined);
    }
    files.delete(taskId);
    store.patchTask(taskId, {
      status: "completed",
      progress: 100,
      uploadedBytes: task.size,
      fileId: completed.id,
      error: undefined,
    });
    refreshUploadedFiles();
  } catch (error) {
    if (controller.signal.aborted) {
      const current = useUploadStore.getState().tasks.find((item) => item.id === taskId);
      if (current?.status === "running") store.patchTask(taskId, { status: "paused" });
    } else store.patchTask(taskId, { status: "failed", error: userMessage(error) });
  } finally {
    controllers.delete(taskId);
    active--;
    queueMicrotask(schedule);
  }
}

function refreshUploadedFiles() {
  const queryClient = getQueryClient();
  // Trigger background EXIF/video thumbnail indexing for newly uploaded media.
  void apiFetch("/v1/gallery/index", { method: "POST" }).catch(() => undefined);
  // Refresh active listings & Immich-style gallery timelines without failing uploads.
  void Promise.all([
    queryClient.invalidateQueries({ queryKey: ["get", "/v1/files"] }),
    queryClient.invalidateQueries({ queryKey: ["get", "/v1/files/{fileId}"] }),
    queryClient.invalidateQueries({ queryKey: ["get", "/v1/files/statistics/drive"] }),
    queryClient.invalidateQueries({ queryKey: ["gallery"] }),
  ]).catch(() => undefined);
}

function schedule() {
  const queryClient = getQueryClient();
  const prefs = queryClient.getQueryData<UserPreferences>(preferencesQueryKey);
  if (!prefs) {
    // Concurrency comes only from the server preferences; never guess a default.
    queryClient.ensureQueryData(preferencesQueryOptions()).then(
      () => queueMicrotask(schedule),
      (error: unknown) => failQueued(error),
    );
    return;
  }
  while (active < prefs.uploads.concurrency) {
    const next = useUploadStore
      .getState()
      .tasks.find((task) => task.status === "queued" && files.has(task.id));
    if (!next) break;
    active++;
    void runTask(next.id);
  }
}

function failQueued(error: unknown) {
  const message = userMessage(error);
  const { tasks, patchTask } = useUploadStore.getState();
  for (const task of tasks) {
    if (task.status === "queued") patchTask(task.id, { status: "failed", error: message });
  }
}

// Raising concurrency (any cached preferences change) starts queued uploads.
getQueryClient()
  .getQueryCache()
  .subscribe((event) => {
    if (
      event.type === "updated" &&
      event.query.queryHash === hashKey(preferencesQueryKey) &&
      event.query.state.data !== undefined
    )
      queueMicrotask(schedule);
  });
