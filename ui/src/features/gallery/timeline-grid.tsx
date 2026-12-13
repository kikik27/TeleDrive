import { Button, cn } from "@heroui/react";
import { useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import { useFileActions } from "@/features/files/mutations";
import { useUploadStore } from "@/features/uploads/store";
import BookmarkIcon from "~icons/gravity-ui/bookmark";
import CheckIcon from "~icons/gravity-ui/check";
import CloudArrowUpIcon from "~icons/gravity-ui/cloud-arrow-up-in";
import FolderPlusIcon from "~icons/gravity-ui/folder-plus";
import PlayIcon from "~icons/gravity-ui/play";
import RefreshIcon from "~icons/gravity-ui/arrows-rotate-left";
import TrashIcon from "~icons/gravity-ui/trash-bin";
import VideoIcon from "~icons/gravity-ui/video";
import {
  addAlbumItems,
  checkUploadDuplicates,
  createAlbum,
  fetchBuckets,
  fetchGalleryStats,
  fetchMemories,
  fetchTimeline,
  formatBucketLabel,
  formatBytes,
  formatDayHeading,
  formatDuration,
  type GalleryMediaItem,
  listAlbums,
  mediaThumbUrl,
  type MemoryGroup,
  removeAlbumItems,
  setArchivedFiles,
  triggerGalleryIndex,
  type UploadDuplicateMatch,
} from "./api";
import { MediaLightbox } from "./media-lightbox";

type MediaFilter = "all" | "photo" | "video";

type MarqueeRect = {
  left: number;
  top: number;
  width: number;
  height: number;
};

function MediaTile({
  item,
  selected,
  selectionMode,
  onTileClick,
  onCheckboxClick,
}: {
  item: GalleryMediaItem;
  selected: boolean;
  selectionMode: boolean;
  onTileClick: (event: React.MouseEvent) => void;
  onCheckboxClick: (event: React.MouseEvent) => void;
}) {
  const [thumbFailed, setThumbFailed] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [retryTick, setRetryTick] = useState(0);

  // If a video poster is still generating in background, auto-retry smoothly up to 3 times.
  useEffect(() => {
    if (!thumbFailed || item.mediaType !== "video" || retryTick >= 3) return;
    const timer = window.setTimeout(() => {
      setThumbFailed(false);
      setRetryTick((n) => n + 1);
    }, 6000);
    return () => window.clearTimeout(timer);
  }, [thumbFailed, item.mediaType, retryTick]);

  const baseThumb = mediaThumbUrl(item, 400);
  const thumbUrl = retryTick > 0 ? `${baseThumb}&r=${retryTick}` : baseThumb;
  const thumb2xUrl = item.mediaType === "photo" ? mediaThumbUrl(item, 800) : thumbUrl;

  return (
    <div
      data-gallery-item-id={item.fileId}
      className={cn(
        "group relative aspect-square select-none overflow-hidden rounded-xl bg-default/25 transition-all duration-150",
        selected ? "ring-2 ring-accent ring-offset-2 ring-offset-background" : "hover:brightness-95",
      )}
    >
      <button
        type="button"
        onClick={onTileClick}
        className="relative block size-full cursor-pointer text-left focus:outline-none focus-visible:ring-2 focus-visible:ring-accent"
      >
        {!thumbFailed ? (
          <img
            src={thumbUrl}
            srcSet={item.mediaType === "photo" ? `${thumbUrl} 1x, ${thumb2xUrl} 2x` : undefined}
            alt={item.name}
            draggable={false}
            loading="lazy"
            decoding="async"
            onLoad={() => setLoaded(true)}
            onError={() => setThumbFailed(true)}
            className={cn(
              "pointer-events-none size-full object-cover transition duration-300 group-hover:scale-[1.03]",
              loaded ? "opacity-100" : "opacity-0",
            )}
          />
        ) : (
          <div className="flex size-full flex-col items-center justify-center gap-1.5 bg-gradient-to-br from-default/35 to-default/15 p-3 text-center text-muted">
            <VideoIcon className="size-7 opacity-70" />
            <span className="line-clamp-2 text-[11px] font-medium">{item.name}</span>
          </div>
        )}

        {/* Video badge */}
        {item.mediaType === "video" && (
          <div className="pointer-events-none absolute bottom-2 right-2 flex items-center gap-1 rounded-full bg-black/70 px-2 py-0.5 text-[11px] font-medium text-white backdrop-blur-sm">
            <PlayIcon className="size-3" />
            <span>{formatDuration(item.durationMs) || "Video"}</span>
          </div>
        )}

        {/* Favorite indicator */}
        {item.bookmarked && (
          <div className="pointer-events-none absolute bottom-2 left-2 flex size-6 items-center justify-center rounded-full bg-black/60 text-amber-400 backdrop-blur-sm">
            <BookmarkIcon className="size-3.5" />
          </div>
        )}
      </button>

      {/* Multi-select checkbox */}
      <button
        type="button"
        data-no-marquee
        aria-label={selected ? `Deselect ${item.name}` : `Select ${item.name}`}
        onClick={(e) => {
          e.stopPropagation();
          onCheckboxClick(e);
        }}
        className={cn(
          "absolute left-2 top-2 z-10 flex size-6 items-center justify-center rounded-full border transition",
          selected
            ? "border-accent bg-accent text-accent-foreground opacity-100 shadow"
            : selectionMode
              ? "border-white/80 bg-black/45 text-white opacity-90"
              : "border-white/70 bg-black/40 text-white opacity-0 group-hover:opacity-100",
        )}
      >
        {selected && <CheckIcon className="size-3.5" />}
      </button>
    </div>
  );
}

export function TimelineGrid({
  albumId,
  initialBookmarked = false,
  initialArchived = false,
  initialPlace,
  initialCamera,
  headerSlot,
}: {
  albumId?: string;
  initialBookmarked?: boolean;
  initialArchived?: boolean;
  initialPlace?: string;
  initialCamera?: string;
  headerSlot?: React.ReactNode;
}) {
  const queryClient = useQueryClient();
  const fileActions = useFileActions();
  const enqueueUploads = useUploadStore((s) => s.enqueue);
  const uploadInputRef = useRef<HTMLInputElement>(null);
  const folderUploadInputRef = useRef<HTMLInputElement>(null);
  const loadMoreRef = useRef<HTMLDivElement>(null);
  const gridAreaRef = useRef<HTMLDivElement>(null);
  const anchorIndexRef = useRef<number | null>(null);
  const justDraggedRef = useRef(false);

  const [mediaType, setMediaType] = useState<MediaFilter>("all");
  const [bookmarkedOnly, setBookmarkedOnly] = useState(initialBookmarked);
  const [archivedOnly, setArchivedOnly] = useState(initialArchived);
  const [activePlace, setActivePlace] = useState(initialPlace ?? "");
  const [activeCamera, setActiveCamera] = useState(initialCamera ?? "");
  const [activeBucket, setActiveBucket] = useState<string>("");
  const [search, setSearch] = useState("");
  const [debouncedSearch, setDebouncedSearch] = useState("");
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [marquee, setMarquee] = useState<MarqueeRect | null>(null);
  const [lightboxIndex, setLightboxIndex] = useState<number | null>(null);
  const [activeMemory, setActiveMemory] = useState<{ items: GalleryMediaItem[]; index: number } | null>(null);
  const [albumPickerOpen, setAlbumPickerOpen] = useState(false);
  const [newAlbumName, setNewAlbumName] = useState("");
  const [isDragging, setIsDragging] = useState(false);
  const [indexing, setIndexing] = useState(false);
  const [checkingDuplicates, setCheckingDuplicates] = useState(false);
  const [pendingUploadCheck, setPendingUploadCheck] = useState<{
    allFiles: File[];
    duplicates: UploadDuplicateMatch[];
  } | null>(null);

  useEffect(() => {
    setBookmarkedOnly(initialBookmarked);
  }, [initialBookmarked]);

  useEffect(() => {
    setArchivedOnly(initialArchived);
  }, [initialArchived]);

  useEffect(() => {
    setActivePlace(initialPlace ?? "");
  }, [initialPlace]);

  useEffect(() => {
    setActiveCamera(initialCamera ?? "");
  }, [initialCamera]);

  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedSearch(search.trim()), 250);
    return () => window.clearTimeout(t);
  }, [search]);

  const timelineQuery = useInfiniteQuery({
    queryKey: [
      "gallery",
      "timeline",
      { albumId, mediaType, bookmarkedOnly, archivedOnly, activePlace, activeCamera, activeBucket, debouncedSearch },
    ],
    queryFn: ({ pageParam }) =>
      fetchTimeline({
        cursor: pageParam || undefined,
        limit: 60,
        mediaType,
        bookmarked: bookmarkedOnly,
        archived: archivedOnly,
        place: activePlace || undefined,
        camera: activeCamera || undefined,
        bucket: activeBucket || undefined,
        albumId,
        q: debouncedSearch || undefined,
      }),
    initialPageParam: "",
    getNextPageParam: (lastPage) => lastPage.nextCursor || undefined,
  });

  const memoriesQuery = useQuery({
    queryKey: ["gallery", "memories"],
    queryFn: fetchMemories,
    enabled: !albumId && !archivedOnly && !activePlace && !activeCamera && !debouncedSearch,
  });

  const bucketsQuery = useQuery({
    queryKey: ["gallery", "buckets", { albumId, mediaType, bookmarkedOnly }],
    queryFn: () => fetchBuckets({ albumId, mediaType, bookmarked: bookmarkedOnly }),
  });

  const statsQuery = useQuery({
    queryKey: ["gallery", "stats"],
    queryFn: fetchGalleryStats,
    enabled: !albumId,
  });

  const albumsQuery = useQuery({
    queryKey: ["gallery", "albums"],
    queryFn: listAlbums,
  });

  const allItems = useMemo(
    () => timelineQuery.data?.pages.flatMap((p) => p.items) ?? [],
    [timelineQuery.data],
  );

  // Group items by local calendar day (Immich timeline sections)
  const groupedDays = useMemo(() => {
    const groups: { key: string; label: string; items: { item: GalleryMediaItem; flatIndex: number }[] }[] = [];
    const byKey = new Map<string, (typeof groups)[number]>();
    allItems.forEach((item, flatIndex) => {
      const d = new Date(item.takenAt);
      const key = Number.isNaN(d.getTime())
        ? "unknown"
        : `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
      let group = byKey.get(key);
      if (!group) {
        group = { key, label: formatDayHeading(item.takenAt), items: [] };
        byKey.set(key, group);
        groups.push(group);
      }
      group.items.push({ item, flatIndex });
    });
    return groups;
  }, [allItems]);

  // Infinite scroll sentinel
  useEffect(() => {
    const el = loadMoreRef.current;
    if (!el || !timelineQuery.hasNextPage || timelineQuery.isFetchingNextPage) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          void timelineQuery.fetchNextPage();
        }
      },
      { rootMargin: "320px 0px" },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [timelineQuery]);

  const invalidateGallery = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["gallery"] }),
      queryClient.invalidateQueries({ queryKey: ["get", "/v1/files"] }),
    ]);
  };

  const selectRangeOrToggle = (flatIndex: number, shiftKey: boolean) => {
    const target = allItems[flatIndex];
    if (!target) return;

    if (shiftKey && anchorIndexRef.current !== null) {
      const start = Math.min(anchorIndexRef.current, flatIndex);
      const end = Math.max(anchorIndexRef.current, flatIndex);
      setSelectedIds((prev) => {
        const next = new Set(prev);
        for (let i = start; i <= end; i++) {
          const entry = allItems[i];
          if (entry) next.add(entry.fileId);
        }
        return next;
      });
      return;
    }

    anchorIndexRef.current = flatIndex;
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(target.fileId)) next.delete(target.fileId);
      else next.add(target.fileId);
      return next;
    });
  };

  const handleTileClick = (flatIndex: number, event: React.MouseEvent) => {
    if (justDraggedRef.current) {
      justDraggedRef.current = false;
      return;
    }
    if (event.shiftKey || event.ctrlKey || event.metaKey || selectedIds.size > 0) {
      event.preventDefault();
      selectRangeOrToggle(flatIndex, event.shiftKey);
      return;
    }
    setLightboxIndex(flatIndex);
  };

  const handleCheckboxClick = (flatIndex: number, event: React.MouseEvent) => {
    selectRangeOrToggle(flatIndex, event.shiftKey);
  };

  const toggleSelectDay = (dayItems: { item: GalleryMediaItem; flatIndex: number }[]) => {
    const ids = dayItems.map((entry) => entry.item.fileId);
    const allSelected = ids.every((id) => selectedIds.has(id));
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (allSelected) {
        for (const id of ids) next.delete(id);
      } else {
        for (const id of ids) next.add(id);
      }
      return next;
    });
    if (dayItems.length > 0) {
      anchorIndexRef.current = dayItems[dayItems.length - 1].flatIndex;
    }
  };

  // Keyboard shortcuts: Ctrl/Cmd+A (select all loaded), Escape (clear selection)
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (lightboxIndex !== null || albumPickerOpen) return;
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "a") {
        if (allItems.length === 0) return;
        event.preventDefault();
        setSelectedIds(new Set(allItems.map((i) => i.fileId)));
      } else if (event.key === "Escape" && selectedIds.size > 0) {
        event.preventDefault();
        setSelectedIds(new Set());
        anchorIndexRef.current = null;
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [albumPickerOpen, allItems, lightboxIndex, selectedIds.size]);

  // Windows Explorer-style drag marquee selection box
  const handleGridPointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0 || lightboxIndex !== null || albumPickerOpen) return;
    const target = event.target as HTMLElement | null;
    if (target?.closest("[data-no-marquee], input, select, textarea, a")) return;

    const startX = event.clientX;
    const startY = event.clientY;
    const additive = event.ctrlKey || event.metaKey || event.shiftKey;
    const baseSelection = additive ? new Set(selectedIds) : new Set<string>();
    let activeDrag = false;

    const onPointerMove = (moveEvent: PointerEvent) => {
      const dx = moveEvent.clientX - startX;
      const dy = moveEvent.clientY - startY;
      if (!activeDrag && Math.hypot(dx, dy) < 8) return;
      activeDrag = true;

      const left = Math.min(startX, moveEvent.clientX);
      const top = Math.min(startY, moveEvent.clientY);
      const right = Math.max(startX, moveEvent.clientX);
      const bottom = Math.max(startY, moveEvent.clientY);
      setMarquee({ left, top, width: right - left, height: bottom - top });

      const container = gridAreaRef.current;
      if (!container) return;
      const next = new Set(baseSelection);
      const tiles = container.querySelectorAll<HTMLElement>("[data-gallery-item-id]");
      tiles.forEach((tile) => {
        const rect = tile.getBoundingClientRect();
        const intersects =
          rect.right >= left && rect.left <= right && rect.bottom >= top && rect.top <= bottom;
        const id = tile.dataset.galleryItemId;
        if (intersects && id) next.add(id);
      });
      setSelectedIds(next);
    };

    const onPointerUp = () => {
      window.removeEventListener("pointermove", onPointerMove);
      window.removeEventListener("pointerup", onPointerUp);
      if (activeDrag) {
        justDraggedRef.current = true;
        window.setTimeout(() => {
          justDraggedRef.current = false;
        }, 0);
      }
      setMarquee(null);
    };

    window.addEventListener("pointermove", onPointerMove);
    window.addEventListener("pointerup", onPointerUp);
  };

  const handleUploadFiles = async (fileList: FileList | File[]) => {
    const files = Array.from(fileList).filter(
      (f) =>
        f.type.startsWith("image/") ||
        f.type.startsWith("video/") ||
        /\.(jpe?g|png|webp|gif|heic|heif|avif|mp4|m4v|mov|mkv|webm|avi|3gp|mts)$/i.test(f.name),
    );
    if (files.length === 0) {
      toast.error("Please select photos or videos to upload.");
      return;
    }

    setCheckingDuplicates(true);
    try {
      const duplicates = await checkUploadDuplicates(files);
      if (duplicates.length > 0) {
        setPendingUploadCheck({ allFiles: files, duplicates });
        return;
      }
    } catch {
      // If duplicate check fails transiently, don't block the user's upload.
    } finally {
      setCheckingDuplicates(false);
    }

    enqueueUploads(files, undefined, "/", albumId);
    toast.success(`Queued ${files.length} media file${files.length === 1 ? "" : "s"} for upload.`);
  };

  const confirmUploadSelection = (skipDuplicates: boolean) => {
    if (!pendingUploadCheck) return;
    const { allFiles, duplicates } = pendingUploadCheck;
    const dupIndexes = new Set(duplicates.map((d) => d.index));
    const chosen = skipDuplicates
      ? allFiles.filter((_, idx) => !dupIndexes.has(idx))
      : allFiles;
    setPendingUploadCheck(null);
    if (chosen.length === 0) {
      toast.info("All selected files are already in your gallery. Nothing to upload!");
      return;
    }
    enqueueUploads(chosen, undefined, "/", albumId);
    toast.success(
      skipDuplicates
        ? `Skipped ${duplicates.length} duplicates · Queued ${chosen.length} new file${chosen.length === 1 ? "" : "s"} for upload.`
        : `Queued all ${chosen.length} files for upload.`,
    );
  };

  const handleTriggerIndex = async () => {
    setIndexing(true);
    try {
      const res = await triggerGalleryIndex();
      toast.success(
        res.seeded > 0
          ? `Discovered ${res.seeded} new media files. Indexing EXIF & thumbnails in background…`
          : "Background metadata & thumbnail indexer triggered.",
      );
      await invalidateGallery();
    } catch (err) {
      toast.error("Failed to trigger media index", { description: userMessage(err) });
    } finally {
      setIndexing(false);
    }
  };

  const handleToggleBookmark = async (item: GalleryMediaItem) => {
    try {
      if (item.bookmarked) {
        await fileActions.removeBookmarks([item.fileId]);
        toast.success("Removed from favorites");
      } else {
        await fileActions.bookmarkFiles([item.fileId]);
        toast.success("Added to favorites");
      }
      await invalidateGallery();
    } catch (err) {
      toast.error("Failed to update favorite", { description: userMessage(err) });
    }
  };

  const handleTrashOne = async (item: GalleryMediaItem) => {
    try {
      await fileActions.trash(item.fileId);
      toast.success(`Moved "${item.name}" to Trash`);
      setLightboxIndex(null);
      await invalidateGallery();
    } catch (err) {
      toast.error("Failed to trash file", { description: userMessage(err) });
    }
  };

  const handleBulkTrash = async () => {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      await fileActions.bulkTrash(ids);
      toast.success(`Moved ${ids.length} item${ids.length === 1 ? "" : "s"} to Trash`);
      setSelectedIds(new Set());
      await invalidateGallery();
    } catch (err) {
      toast.error("Bulk trash failed", { description: userMessage(err) });
    }
  };

  const handleBulkArchive = async (archive: boolean) => {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      await setArchivedFiles(ids, archive);
      toast.success(
        archive
          ? `Archived ${ids.length} item${ids.length === 1 ? "" : "s"} (hidden from main timeline)`
          : `Unarchived ${ids.length} item${ids.length === 1 ? "" : "s"}`,
      );
      setSelectedIds(new Set());
      await invalidateGallery();
    } catch (err) {
      toast.error("Failed to update archive", { description: userMessage(err) });
    }
  };

  const handleBulkFavorite = async () => {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      await fileActions.bookmarkFiles(ids);
      toast.success(`Favorited ${ids.length} item${ids.length === 1 ? "" : "s"}`);
      setSelectedIds(new Set());
      await invalidateGallery();
    } catch (err) {
      toast.error("Failed to favorite items", { description: userMessage(err) });
    }
  };

  const handleAddToAlbum = async (targetAlbumId: string, fileIds: string[]) => {
    try {
      const res = await addAlbumItems(targetAlbumId, fileIds);
      toast.success(`Added ${res.added} item${res.added === 1 ? "" : "s"} to album`);
      setAlbumPickerOpen(false);
      setSelectedIds(new Set());
      await invalidateGallery();
    } catch (err) {
      toast.error("Could not add to album", { description: userMessage(err) });
    }
  };

  const handleCreateAndAddToAlbum = async () => {
    const title = newAlbumName.trim();
    if (!title) return;
    try {
      const created = await createAlbum(title);
      setNewAlbumName("");
      await handleAddToAlbum(created.id, Array.from(selectedIds));
    } catch (err) {
      toast.error("Could not create album", { description: userMessage(err) });
    }
  };

  const handleRemoveFromCurrentAlbum = async () => {
    if (!albumId || selectedIds.size === 0) return;
    try {
      const res = await removeAlbumItems(albumId, Array.from(selectedIds));
      toast.success(`Removed ${res.removed} item${res.removed === 1 ? "" : "s"} from album`);
      setSelectedIds(new Set());
      await invalidateGallery();
    } catch (err) {
      toast.error("Could not remove items from album", { description: userMessage(err) });
    }
  };

  const selectionCount = selectedIds.size;
  const albums = albumsQuery.data ?? [];
  const buckets = bucketsQuery.data ?? [];
  const stats = statsQuery.data;

  return (
    <div
      className="relative flex min-h-full flex-col gap-5"
      onDragOver={(e) => {
        e.preventDefault();
        setIsDragging(true);
      }}
      onDragLeave={(e) => {
        if (e.currentTarget === e.target) setIsDragging(false);
      }}
      onDrop={(e) => {
        e.preventDefault();
        setIsDragging(false);
        if (e.dataTransfer.files?.length) {
          void handleUploadFiles(e.dataTransfer.files);
        }
      }}
    >
      {isDragging && (
        <div className="pointer-events-none fixed inset-4 z-40 flex items-center justify-center rounded-2xl border-2 border-dashed border-accent bg-background/85 backdrop-blur-sm">
          <div className="text-center">
            <CloudArrowUpIcon className="mx-auto mb-2 size-10 text-accent" />
            <p className="text-lg font-semibold">Drop photos or videos to upload to Telegram</p>
          </div>
        </div>
      )}

      {headerSlot}

      {/* Top Filter & Actions Bar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-1.5">
          {(["all", "photo", "video"] as const).map((tab) => (
            <Button
              key={tab}
              size="sm"
              variant={mediaType === tab && !bookmarkedOnly ? "primary" : "ghost"}
              className="rounded-full px-3.5 capitalize"
              onPress={() => {
                setMediaType(tab);
                setBookmarkedOnly(false);
              }}
            >
              {tab === "all" ? "All Media" : tab === "photo" ? "Photos" : "Videos"}
            </Button>
          ))}
          <Button
            size="sm"
            variant={bookmarkedOnly ? "primary" : "ghost"}
            className="rounded-full px-3.5"
            onPress={() => {
              setBookmarkedOnly((v) => !v);
              setArchivedOnly(false);
            }}
          >
            <BookmarkIcon className="size-3.5" />
            Favorites
          </Button>
          {!albumId && (
            <Button
              size="sm"
              variant={archivedOnly ? "primary" : "ghost"}
              className="rounded-full px-3.5"
              onPress={() => {
                setArchivedOnly((v) => !v);
                setBookmarkedOnly(false);
              }}
            >
              Archive
            </Button>
          )}
          {activePlace && (
            <Button
              size="sm"
              variant="secondary"
              className="rounded-full px-3"
              onPress={() => setActivePlace("")}
            >
              Place: {activePlace} ✕
            </Button>
          )}
          {activeCamera && (
            <Button
              size="sm"
              variant="secondary"
              className="rounded-full px-3"
              onPress={() => setActiveCamera("")}
            >
              Camera: {activeCamera} ✕
            </Button>
          )}
          {activeBucket && (
            <Button
              size="sm"
              variant="secondary"
              className="rounded-full px-3"
              onPress={() => setActiveBucket("")}
            >
              {formatBucketLabel(activeBucket)} ✕
            </Button>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Filter by filename…"
            className="h-9 w-44 rounded-full border border-border bg-surface px-3.5 text-sm outline-none focus:border-accent sm:w-56"
          />
          {!albumId && (
            <Button
              size="sm"
              variant="ghost"
              isDisabled={indexing}
              onPress={() => void handleTriggerIndex()}
              aria-label="Scan and index EXIF dates and video thumbnails"
            >
              <RefreshIcon className={cn("size-4", indexing && "animate-spin")} />
              <span className="hidden sm:inline">
                {stats?.pendingIndex ? `Index (${stats.pendingIndex})` : "Sync Index"}
              </span>
            </Button>
          )}
          <input
            ref={uploadInputRef}
            type="file"
            multiple
            accept="image/*,video/*"
            className="hidden"
            onChange={(e) => {
              if (e.target.files?.length) {
                void handleUploadFiles(e.target.files);
                e.target.value = "";
              }
            }}
          />
          <input
            ref={folderUploadInputRef}
            type="file"
            multiple
            // @ts-expect-error webkitdirectory is supported in Chromium/Firefox/Safari for folder picking
            webkitdirectory=""
            className="hidden"
            onChange={(e) => {
              if (e.target.files?.length) {
                void handleUploadFiles(e.target.files);
                e.target.value = "";
              }
            }}
          />
          <Button
            size="sm"
            variant="secondary"
            className="rounded-full px-3.5"
            isDisabled={checkingDuplicates}
            onPress={() => folderUploadInputRef.current?.click()}
          >
            <FolderPlusIcon className="size-4" />
            <span className="hidden sm:inline">Upload Folder</span>
          </Button>
          <Button
            size="sm"
            variant="primary"
            className="rounded-full px-4"
            isDisabled={checkingDuplicates}
            onPress={() => uploadInputRef.current?.click()}
          >
            <CloudArrowUpIcon className="size-4" />
            {checkingDuplicates ? "Checking…" : "Upload"}
          </Button>
        </div>
      </div>

      {/* Compact Stats Pill Bar */}
      {!albumId && stats && (
        <div className="flex flex-wrap items-center gap-4 text-xs text-muted">
          <span>
            <strong className="text-foreground">{stats.totalPhotos}</strong> photos
          </span>
          <span>
            <strong className="text-foreground">{stats.totalVideos}</strong> videos
          </span>
          <span>
            <strong className="text-foreground">{stats.totalAlbums}</strong> albums
          </span>
          {stats.pendingIndex > 0 && (
            <span className="text-amber-500">
              {stats.pendingIndex} indexing in background…
            </span>
          )}
        </div>
      )}

      {/* Immich-style Memories Strip ("On This Day" / Past Years) */}
      {!albumId &&
        !archivedOnly &&
        !bookmarkedOnly &&
        !activePlace &&
        !activeCamera &&
        !debouncedSearch &&
        (memoriesQuery.data?.length ?? 0) > 0 && (
          <section data-no-marquee className="space-y-2">
            <h2 className="text-xs font-semibold uppercase tracking-wider text-muted">Memories</h2>
            <div className="flex gap-3 overflow-x-auto pb-1">
              {(memoriesQuery.data ?? []).map((mem: MemoryGroup) => {
                const cover = mem.items[0];
                if (!cover) return null;
                return (
                  <button
                    key={mem.key}
                    type="button"
                    onClick={() => setActiveMemory({ items: mem.items, index: 0 })}
                    className="group relative h-32 w-52 shrink-0 overflow-hidden rounded-2xl border border-border bg-default/30 text-left shadow-sm transition hover:border-accent/50"
                  >
                    <img
                      src={mediaThumbUrl(cover, 400)}
                      alt={mem.title}
                      className="size-full object-cover transition duration-300 group-hover:scale-105"
                    />
                    <div className="pointer-events-none absolute inset-0 bg-gradient-to-t from-black/85 via-black/25 to-transparent p-3 flex flex-col justify-end text-white">
                      <p className="text-sm font-semibold leading-tight">{mem.title}</p>
                      <p className="text-[11px] text-white/75">
                        {mem.subtitle} · {mem.itemCount} items
                      </p>
                    </div>
                  </button>
                );
              })}
            </div>
          </section>
        )}

      {/* Multi-select Sticky Action Bar */}
      {selectionCount > 0 && (
        <div
          data-no-marquee
          className="sticky top-0 z-30 flex flex-wrap items-center justify-between gap-2 rounded-2xl border border-accent/30 bg-surface/95 px-4 py-2.5 shadow-lg backdrop-blur-md"
        >
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-sm font-semibold">{selectionCount} selected</span>
            <span className="hidden text-xs text-muted md:inline">
              Drag box · Shift+Click range · Ctrl+Click · Ctrl+A
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="secondary" onPress={() => setAlbumPickerOpen(true)}>
              <FolderPlusIcon className="size-4" />
              Add to Album
            </Button>
            <Button size="sm" variant="ghost" onPress={() => void handleBulkFavorite()}>
              <BookmarkIcon className="size-4" />
              Favorite
            </Button>
            {!albumId && (
              <Button size="sm" variant="ghost" onPress={() => void handleBulkArchive(!archivedOnly)}>
                {archivedOnly ? "Unarchive" : "Archive"}
              </Button>
            )}
            {albumId && (
              <Button size="sm" variant="ghost" onPress={() => void handleRemoveFromCurrentAlbum()}>
                Remove from Album
              </Button>
            )}
            <Button
              size="sm"
              variant="ghost"
              className="text-danger"
              onPress={() => void handleBulkTrash()}
            >
              <TrashIcon className="size-4" />
              Trash
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onPress={() => {
                setSelectedIds(new Set());
                anchorIndexRef.current = null;
              }}
            >
              Clear
            </Button>
          </div>
        </div>
      )}

      {/* Explorer Drag Marquee Overlay */}
      {marquee && (
        <div
          className="pointer-events-none fixed z-40 rounded-md border-2 border-accent bg-accent/15 shadow-sm"
          style={{
            left: marquee.left,
            top: marquee.top,
            width: marquee.width,
            height: marquee.height,
          }}
        />
      )}

      {/* Main Timeline + Right-Rail Month Scrubber */}
      <div className="flex min-h-0 flex-1 gap-6">
        <div
          ref={gridAreaRef}
          onPointerDown={handleGridPointerDown}
          className="min-w-0 flex-1 select-none space-y-7 pb-12"
        >
          {timelineQuery.isLoading ? (
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
              {Array.from({ length: 18 }).map((_, i) => (
                <div key={i} className="aspect-square animate-pulse rounded-xl bg-default/30" />
              ))}
            </div>
          ) : timelineQuery.isError ? (
            <div className="rounded-2xl border border-danger/30 bg-danger/10 p-6 text-sm text-danger">
              Failed to load gallery: {userMessage(timelineQuery.error)}
            </div>
          ) : groupedDays.length === 0 ? (
            <div className="flex flex-col items-center justify-center rounded-2xl border border-dashed border-border py-16 text-center">
              <CloudArrowUpIcon className="mb-3 size-10 text-muted" />
              <p className="text-base font-semibold">No photos or videos yet</p>
              <p className="mt-1 max-w-md text-sm text-muted">
                Drag and drop photos/videos here, click Upload, or import your existing media from a
                Telegram group via the Import TG menu.
              </p>
            </div>
          ) : (
            groupedDays.map((group) => {
              const allDaySelected =
                group.items.length > 0 && group.items.every(({ item }) => selectedIds.has(item.fileId));
              return (
                <section key={group.key} className="space-y-2.5">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2.5">
                      <button
                        type="button"
                        data-no-marquee
                        onClick={() => toggleSelectDay(group.items)}
                        aria-label={
                          allDaySelected
                            ? `Deselect all items from ${group.label}`
                            : `Select all items from ${group.label}`
                        }
                        className={cn(
                          "flex size-5 items-center justify-center rounded-full border transition",
                          allDaySelected
                            ? "border-accent bg-accent text-accent-foreground"
                            : "border-border text-transparent hover:border-accent/60 hover:text-muted",
                        )}
                      >
                        <CheckIcon className="size-3" />
                      </button>
                      <h2 className="text-sm font-semibold tracking-tight text-foreground">
                        {group.label}
                      </h2>
                    </div>
                    <span className="text-xs text-muted">{group.items.length}</span>
                  </div>
                  <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
                    {group.items.map(({ item, flatIndex }) => (
                      <MediaTile
                        key={item.fileId}
                        item={item}
                        selected={selectedIds.has(item.fileId)}
                        selectionMode={selectionCount > 0}
                        onTileClick={(event) => handleTileClick(flatIndex, event)}
                        onCheckboxClick={(event) => handleCheckboxClick(flatIndex, event)}
                      />
                    ))}
                  </div>
                </section>
              );
            })
          )}

          {/* Infinite Scroll Sentinel */}
          <div ref={loadMoreRef} className="flex justify-center py-4">
            {timelineQuery.isFetchingNextPage && (
              <span className="text-xs text-muted">Loading more media…</span>
            )}
            {timelineQuery.hasNextPage && !timelineQuery.isFetchingNextPage && (
              <Button size="sm" variant="ghost" onPress={() => void timelineQuery.fetchNextPage()}>
                Load more
              </Button>
            )}
          </div>
        </div>

        {/* Right-Rail Immich Timeline Scrubber */}
        {buckets.length > 0 && (
          <aside className="hidden w-32 shrink-0 lg:block">
            <div className="sticky top-4 max-h-[calc(100dvh-10rem)] space-y-1 overflow-y-auto border-l border-border pl-3">
              <p className="mb-2 text-[10px] font-semibold uppercase tracking-wider text-muted">
                Timeline
              </p>
              <button
                type="button"
                onClick={() => setActiveBucket("")}
                className={cn(
                  "flex w-full items-center justify-between rounded-lg px-2 py-1 text-left text-xs transition",
                  !activeBucket
                    ? "bg-accent/15 font-semibold text-accent"
                    : "text-muted hover:bg-default/25 hover:text-foreground",
                )}
              >
                <span>All dates</span>
              </button>
              {buckets.map((b) => (
                <button
                  key={b.bucket}
                  type="button"
                  onClick={() => setActiveBucket(activeBucket === b.bucket ? "" : b.bucket)}
                  className={cn(
                    "flex w-full items-center justify-between rounded-lg px-2 py-1 text-left text-xs transition",
                    activeBucket === b.bucket
                      ? "bg-accent/15 font-semibold text-accent"
                      : "text-muted hover:bg-default/25 hover:text-foreground",
                  )}
                >
                  <span className="truncate">{formatBucketLabel(b.bucket)}</span>
                  <span className="ml-1 text-[10px] opacity-70">{b.count}</span>
                </button>
              ))}
            </div>
          </aside>
        )}
      </div>

      {/* Pre-Upload Duplicate Detection Confirmation Modal */}
      {pendingUploadCheck && (() => {
        const dupCount = pendingUploadCheck.duplicates.length;
        const totalCount = pendingUploadCheck.allFiles.length;
        const newCount = totalCount - dupCount;
        const dupIndexes = new Set(pendingUploadCheck.duplicates.map((d) => d.index));
        const dupBytes = pendingUploadCheck.duplicates.reduce((s, d) => s + d.size, 0);
        const newBytes = pendingUploadCheck.allFiles.reduce(
          (s, f, idx) => (dupIndexes.has(idx) ? s : s + f.size),
          0,
        );
        return (
          <div
            data-no-marquee
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/65 p-4 backdrop-blur-sm"
            role="dialog"
            aria-modal="true"
            aria-label="Duplicate files detected"
          >
            <div className="w-full max-w-lg rounded-2xl border border-border bg-surface p-5 shadow-2xl">
              <h3 className="text-base font-semibold">
                {dupCount} duplicate {dupCount === 1 ? "file" : "files"} already in your gallery
              </h3>
              <p className="mt-1 text-xs leading-relaxed text-muted">
                Found <strong className="text-amber-500">{dupCount} duplicates ({formatBytes(dupBytes)})</strong>{" "}
                matching existing files (same name &amp; size), and{" "}
                <strong className="text-foreground">{newCount} new files ({formatBytes(newBytes)})</strong>.
                Do you want to skip the duplicates and upload only the new ones?
              </p>

              <div className="mt-3 max-h-52 divide-y divide-border overflow-y-auto rounded-xl border border-border bg-background/60 text-xs">
                {pendingUploadCheck.duplicates.slice(0, 100).map((d) => (
                  <div key={`${d.index}-${d.name}`} className="flex items-center justify-between gap-2 px-3 py-2">
                    <span className="min-w-0 truncate font-medium text-foreground">{d.name}</span>
                    <span className="shrink-0 text-muted">{formatBytes(d.size)}</span>
                  </div>
                ))}
                {dupCount > 100 && (
                  <p className="px-3 py-2 text-center text-muted">
                    …and {dupCount - 100} more duplicate files
                  </p>
                )}
              </div>

              <div className="mt-4 flex flex-wrap items-center justify-end gap-2">
                <Button size="sm" variant="ghost" onPress={() => setPendingUploadCheck(null)}>
                  Cancel
                </Button>
                <Button size="sm" variant="secondary" onPress={() => confirmUploadSelection(false)}>
                  Upload All Anyway ({totalCount})
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  isDisabled={newCount === 0}
                  onPress={() => confirmUploadSelection(true)}
                >
                  {newCount > 0
                    ? `Skip Duplicates & Upload ${newCount} New`
                    : "All Files Already Uploaded"}
                </Button>
              </div>
            </div>
          </div>
        );
      })()}

      {/* Add-to-Album Modal */}
      {albumPickerOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4 backdrop-blur-sm"
          role="dialog"
          aria-modal="true"
        >
          <div className="w-full max-w-md rounded-2xl border border-border bg-surface p-5 shadow-2xl">
            <h3 className="text-base font-semibold">Add {selectionCount} items to album</h3>
            <div className="mt-4 max-h-60 space-y-1.5 overflow-y-auto">
              {albums.map((a) => (
                <button
                  key={a.id}
                  type="button"
                  onClick={() => void handleAddToAlbum(a.id, Array.from(selectedIds))}
                  className="flex w-full items-center justify-between rounded-xl border border-border px-3.5 py-2.5 text-left text-sm transition hover:border-accent hover:bg-accent/5"
                >
                  <span className="font-medium">{a.title}</span>
                  <span className="text-xs text-muted">{a.itemCount} items</span>
                </button>
              ))}
              {albums.length === 0 && (
                <p className="py-3 text-center text-xs text-muted">No albums yet. Create one below.</p>
              )}
            </div>
            <div className="mt-4 flex gap-2 border-t border-border pt-4">
              <input
                type="text"
                value={newAlbumName}
                onChange={(e) => setNewAlbumName(e.target.value)}
                placeholder="New album name…"
                className="min-w-0 flex-1 rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
              />
              <Button
                size="sm"
                variant="primary"
                isDisabled={!newAlbumName.trim()}
                onPress={() => void handleCreateAndAddToAlbum()}
              >
                Create & Add
              </Button>
            </div>
            <div className="mt-3 flex justify-end">
              <Button size="sm" variant="ghost" onPress={() => setAlbumPickerOpen(false)}>
                Cancel
              </Button>
            </div>
          </div>
        </div>
      )}

      {/* Fullscreen Immich Lightbox (Timeline or Memory) */}
      {activeMemory !== null && (
        <MediaLightbox
          items={activeMemory.items}
          index={activeMemory.index}
          albums={albums}
          onClose={() => setActiveMemory(null)}
          onIndexChange={(idx) => setActiveMemory((prev) => (prev ? { ...prev, index: idx } : null))}
          onToggleBookmark={handleToggleBookmark}
          onAddToAlbum={handleAddToAlbum}
          onTrash={handleTrashOne}
        />
      )}
      {lightboxIndex !== null && (
        <MediaLightbox
          items={allItems}
          index={lightboxIndex}
          albums={albums}
          onClose={() => setLightboxIndex(null)}
          onIndexChange={setLightboxIndex}
          onToggleBookmark={handleToggleBookmark}
          onAddToAlbum={handleAddToAlbum}
          onTrash={handleTrashOne}
        />
      )}
    </div>
  );
}
