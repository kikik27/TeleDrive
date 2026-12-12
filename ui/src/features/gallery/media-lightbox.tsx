import { Button } from "@heroui/react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { FileEntry } from "@/api/types";
import { VideoViewer } from "@/components/viewers/video-viewer";
import { ShareDialog } from "@/features/files/share-dialog";
import BookmarkIcon from "~icons/gravity-ui/bookmark";
import ChevronLeftIcon from "~icons/gravity-ui/chevron-left";
import ChevronRightIcon from "~icons/gravity-ui/chevron-right";
import DownloadIcon from "~icons/gravity-ui/arrow-down-to-line";
import ShareIcon from "~icons/gravity-ui/arrow-shape-turn-up-right";
import InfoIcon from "~icons/gravity-ui/circle-info";
import TrashIcon from "~icons/gravity-ui/trash-bin";
import CloseIcon from "~icons/gravity-ui/xmark";
import {
  formatBytes,
  formatDuration,
  type GalleryAlbum,
  type GalleryMediaItem,
  mediaOriginalUrl,
  mediaThumbUrl,
} from "./api";

export function MediaLightbox({
  items,
  index,
  albums,
  onClose,
  onIndexChange,
  onToggleBookmark,
  onAddToAlbum,
  onTrash,
}: {
  items: GalleryMediaItem[];
  index: number;
  albums: GalleryAlbum[];
  onClose: () => void;
  onIndexChange: (nextIndex: number) => void;
  onToggleBookmark: (item: GalleryMediaItem) => Promise<void>;
  onAddToAlbum: (albumId: string, fileIds: string[]) => Promise<void>;
  onTrash: (item: GalleryMediaItem) => Promise<void>;
}) {
  const item = items[index];
  const [showInfo, setShowInfo] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  const [zoomed, setZoomed] = useState(false);
  const [selectedAlbumId, setSelectedAlbumId] = useState("");
  const touchStartX = useRef<number | null>(null);

  const hasPrev = index > 0;
  const hasNext = index < items.length - 1;

  useEffect(() => {
    setZoomed(false);
  }, [item?.fileId]);

  useEffect(() => {
    if (!item || shareOpen) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.target instanceof HTMLInputElement || event.target instanceof HTMLSelectElement) {
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        onClose();
      } else if (event.key === "ArrowLeft" && hasPrev) {
        event.preventDefault();
        onIndexChange(index - 1);
      } else if (event.key === "ArrowRight" && hasNext) {
        event.preventDefault();
        onIndexChange(index + 1);
      } else if (event.key.toLowerCase() === "i") {
        event.preventDefault();
        setShowInfo((prev) => !prev);
      } else if (event.key.toLowerCase() === "f") {
        event.preventDefault();
        void onToggleBookmark(item);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [hasNext, hasPrev, index, item, onClose, onIndexChange, onToggleBookmark, shareOpen]);

  const itemFileEntry = useMemo<FileEntry | null>(() => {
    if (!item) return null;
    return {
      id: item.fileId,
      name: item.name,
      kind: "file",
      status: "active",
      mimeType: item.mimeType || (item.mediaType === "video" ? "video/mp4" : "image/jpeg"),
      size: item.size,
      modTime: item.modTime,
      createdAt: item.takenAt,
      updatedAt: item.modTime,
      generation: item.generation,
      encryption: false,
    };
  }, [item]);

  if (!item) return null;

  const originalUrl = mediaOriginalUrl(item, false);
  const downloadUrl = mediaOriginalUrl(item, true);
  const displayPhotoUrl =
    item.mediaType === "photo" && !/\.gif$/i.test(item.name) && item.mimeType !== "image/gif"
      ? mediaThumbUrl(item, 1920)
      : originalUrl;

  const takenFormatted = new Intl.DateTimeFormat(undefined, {
    dateStyle: "full",
    timeStyle: "short",
  }).format(new Date(item.takenAt));

  return (
    <div
      className="fixed inset-0 z-50 flex flex-col bg-black/95 text-white backdrop-blur-md"
      role="dialog"
      aria-modal="true"
      aria-label={item.name}
      onTouchStart={(e) => {
        touchStartX.current = e.touches[0]?.clientX ?? null;
      }}
      onTouchEnd={(e) => {
        if (touchStartX.current === null || zoomed) return;
        const endX = e.changedTouches[0]?.clientX ?? touchStartX.current;
        const dx = endX - touchStartX.current;
        touchStartX.current = null;
        if (dx > 60 && hasPrev) onIndexChange(index - 1);
        if (dx < -60 && hasNext) onIndexChange(index + 1);
      }}
    >
      {/* Top Toolbar */}
      <header className="flex h-14 shrink-0 items-center justify-between gap-3 border-b border-white/10 bg-black/60 px-3 sm:px-5">
        <div className="flex min-w-0 items-center gap-3">
          <Button
            isIconOnly
            variant="ghost"
            size="sm"
            className="text-white hover:bg-white/15"
            aria-label="Close viewer"
            onPress={onClose}
          >
            <CloseIcon className="size-5" />
          </Button>
          <div className="min-w-0">
            <p className="truncate text-sm font-medium">{item.name}</p>
            <p className="truncate text-xs text-white/60">
              {takenFormatted} · {index + 1} / {items.length}
            </p>
          </div>
        </div>

        <div className="flex items-center gap-1.5">
          <Button
            isIconOnly
            variant="ghost"
            size="sm"
            className={
              item.bookmarked
                ? "text-amber-400 hover:bg-white/15"
                : "text-white/80 hover:bg-white/15 hover:text-white"
            }
            aria-label={item.bookmarked ? "Remove from favorites" : "Add to favorites"}
            onPress={() => void onToggleBookmark(item)}
          >
            <BookmarkIcon className="size-4" />
          </Button>
          <Button
            isIconOnly
            variant="ghost"
            size="sm"
            className="text-white/80 hover:bg-white/15 hover:text-white"
            aria-label="Share media"
            onPress={() => setShareOpen(true)}
          >
            <ShareIcon className="size-4" />
          </Button>
          <a
            href={downloadUrl}
            download={item.name}
            className="inline-flex size-8 items-center justify-center rounded-lg text-white/80 transition hover:bg-white/15 hover:text-white"
            aria-label="Download original"
            title="Download original"
          >
            <DownloadIcon className="size-4" />
          </a>
          <Button
            isIconOnly
            variant="ghost"
            size="sm"
            className={
              showInfo
                ? "bg-white/20 text-white"
                : "text-white/80 hover:bg-white/15 hover:text-white"
            }
            aria-label="Toggle details"
            onPress={() => setShowInfo((v) => !v)}
          >
            <InfoIcon className="size-4" />
          </Button>
          <Button
            isIconOnly
            variant="ghost"
            size="sm"
            className="text-white/80 hover:bg-red-500/25 hover:text-red-300"
            aria-label="Move to trash"
            onPress={() => void onTrash(item)}
          >
            <TrashIcon className="size-4" />
          </Button>
        </div>
      </header>

      {/* Main Content + Optional Info Sidebar */}
      <div className="relative flex min-h-0 flex-1 overflow-hidden">
        <div className="relative flex min-w-0 flex-1 items-center justify-center overflow-hidden p-2 sm:p-6">
          {hasPrev && (
            <button
              type="button"
              onClick={() => onIndexChange(index - 1)}
              aria-label="Previous media"
              className="absolute left-3 top-1/2 z-20 flex size-11 -translate-y-1/2 items-center justify-center rounded-full bg-black/55 text-white/90 transition hover:bg-black/80"
            >
              <ChevronLeftIcon className="size-5" />
            </button>
          )}

          {item.mediaType === "video" && itemFileEntry ? (
            <div className="h-full w-full max-w-6xl">
              <VideoViewer key={item.fileId} file={itemFileEntry} url={originalUrl} />
            </div>
          ) : (
            <div className="flex h-full w-full items-center justify-center overflow-auto">
              <img
                key={item.fileId}
                src={zoomed ? originalUrl : displayPhotoUrl}
                alt={item.name}
                onClick={() => setZoomed((z) => !z)}
                className={
                  zoomed
                    ? "max-h-none max-w-none cursor-zoom-out select-none"
                    : "max-h-full max-w-full cursor-zoom-in select-none rounded object-contain transition-transform duration-150"
                }
              />
            </div>
          )}

          {hasNext && (
            <button
              type="button"
              onClick={() => onIndexChange(index + 1)}
              aria-label="Next media"
              className="absolute right-3 top-1/2 z-20 flex size-11 -translate-y-1/2 items-center justify-center rounded-full bg-black/55 text-white/90 transition hover:bg-black/80"
            >
              <ChevronRightIcon className="size-5" />
            </button>
          )}
        </div>

        {/* Immich-style Details Drawer */}
        {showInfo && (
          <aside className="w-80 shrink-0 overflow-y-auto border-l border-white/10 bg-zinc-950/95 p-5 text-sm">
            <h3 className="mb-4 text-xs font-semibold uppercase tracking-wider text-white/50">
              Media Details
            </h3>
            <dl className="space-y-3">
              <div>
                <dt className="text-xs text-white/50">Filename</dt>
                <dd className="break-all font-medium text-white">{item.name}</dd>
              </div>
              <div>
                <dt className="text-xs text-white/50">Date taken</dt>
                <dd className="text-white/90">{takenFormatted}</dd>
              </div>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <dt className="text-xs text-white/50">Size</dt>
                  <dd className="text-white/90">{formatBytes(item.size)}</dd>
                </div>
                <div>
                  <dt className="text-xs text-white/50">Type</dt>
                  <dd className="text-white/90">{item.mimeType || item.mediaType}</dd>
                </div>
              </div>
              {item.width && item.height && (
                <div>
                  <dt className="text-xs text-white/50">Resolution</dt>
                  <dd className="text-white/90">
                    {item.width} × {item.height} px
                  </dd>
                </div>
              )}
              {item.durationMs ? (
                <div>
                  <dt className="text-xs text-white/50">Duration</dt>
                  <dd className="text-white/90">{formatDuration(item.durationMs)}</dd>
                </div>
              ) : null}
              {(item.cameraMake || item.cameraModel) && (
                <div>
                  <dt className="text-xs text-white/50">Camera</dt>
                  <dd className="text-white/90">
                    {[item.cameraMake, item.cameraModel].filter(Boolean).join(" ")}
                  </dd>
                </div>
              )}
              {(item.locationCity || (item.latitude !== undefined && item.longitude !== undefined)) && (
                <div>
                  <dt className="text-xs text-white/50">Location</dt>
                  <dd className="text-white/90">
                    {[item.locationCity, item.locationRegion, item.locationCountry]
                      .filter(Boolean)
                      .join(", ") ||
                      `${item.latitude?.toFixed(4)}, ${item.longitude?.toFixed(4)}`}
                    {item.latitude !== undefined && item.longitude !== undefined && (
                      <a
                        href={`https://www.openstreetmap.org/?mlat=${item.latitude}&mlon=${item.longitude}#map=13/${item.latitude}/${item.longitude}`}
                        target="_blank"
                        rel="noreferrer"
                        className="mt-0.5 block text-xs text-sky-400 hover:underline"
                      >
                        Open on Map ↗
                      </a>
                    )}
                  </dd>
                </div>
              )}
            </dl>

            {albums.length > 0 && (
              <div className="mt-6 border-t border-white/10 pt-4">
                <p className="mb-2 text-xs font-semibold uppercase tracking-wider text-white/50">
                  Add to Album
                </p>
                <div className="flex gap-2">
                  <select
                    value={selectedAlbumId}
                    onChange={(e) => setSelectedAlbumId(e.target.value)}
                    className="min-w-0 flex-1 rounded-lg border border-white/15 bg-zinc-900 px-2.5 py-1.5 text-xs text-white"
                  >
                    <option value="">Choose album…</option>
                    {albums.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.title}
                      </option>
                    ))}
                  </select>
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={!selectedAlbumId}
                    onPress={() => {
                      if (!selectedAlbumId) return;
                      void onAddToAlbum(selectedAlbumId, [item.fileId]);
                    }}
                  >
                    Add
                  </Button>
                </div>
              </div>
            )}
          </aside>
        )}
      </div>

      <ShareDialog
        file={shareOpen ? (itemFileEntry ?? undefined) : undefined}
        onOpenChange={(open) => setShareOpen(open)}
      />
    </div>
  );
}
