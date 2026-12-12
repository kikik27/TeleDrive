import { Button, cn } from "@heroui/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import {
  fetchPublicAlbum,
  formatBytes,
  formatDayHeading,
  formatDuration,
  type GalleryMediaItem,
  publicAlbumContentUrl,
  publicAlbumThumbUrl,
  unlockPublicAlbum,
} from "@/features/gallery/api";
import DownloadIcon from "~icons/gravity-ui/arrow-down-to-line";
import ChevronLeftIcon from "~icons/gravity-ui/chevron-left";
import ChevronRightIcon from "~icons/gravity-ui/chevron-right";
import LockIcon from "~icons/gravity-ui/lock";
import PlayIcon from "~icons/gravity-ui/play";
import VideoIcon from "~icons/gravity-ui/video";
import CloseIcon from "~icons/gravity-ui/xmark";

export const Route = createFileRoute("/share-album/$token")({
  component: PublicSharedAlbumPage,
});

function PublicTile({
  token,
  item,
  onOpen,
}: {
  token: string;
  item: GalleryMediaItem;
  onOpen: () => void;
}) {
  const [failed, setFailed] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const thumb = publicAlbumThumbUrl(token, item.fileId, 420);

  return (
    <button
      type="button"
      onClick={onOpen}
      className="group relative aspect-square overflow-hidden rounded-xl bg-default/25 text-left transition hover:brightness-95 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent"
    >
      {!failed ? (
        <img
          src={thumb}
          alt={item.name}
          loading="lazy"
          decoding="async"
          onLoad={() => setLoaded(true)}
          onError={() => setFailed(true)}
          className={cn(
            "size-full object-cover transition duration-300 group-hover:scale-[1.03]",
            loaded ? "opacity-100" : "opacity-0",
          )}
        />
      ) : (
        <div className="flex size-full flex-col items-center justify-center gap-1.5 bg-default/20 p-3 text-center text-muted">
          <VideoIcon className="size-7 opacity-70" />
          <span className="line-clamp-2 text-[11px] font-medium">{item.name}</span>
        </div>
      )}

      {item.mediaType === "video" && (
        <div className="pointer-events-none absolute bottom-2 right-2 flex items-center gap-1 rounded-full bg-black/70 px-2 py-0.5 text-[11px] font-medium text-white backdrop-blur-sm">
          <PlayIcon className="size-3" />
          <span>{formatDuration(item.durationMs) || "Video"}</span>
        </div>
      )}
    </button>
  );
}

function PublicSharedAlbumPage() {
  const { token } = Route.useParams();
  const queryClient = useQueryClient();
  const [password, setPassword] = useState("");
  const [unlocking, setUnlocking] = useState(false);
  const [activeIndex, setActiveIndex] = useState<number | null>(null);
  const [zoomed, setZoomed] = useState(false);

  const albumQuery = useQuery({
    queryKey: ["gallery", "public-album", token],
    queryFn: () => fetchPublicAlbum(token),
    retry: false,
  });

  const album = albumQuery.data;
  const items = album?.items ?? [];
  const activeItem = activeIndex !== null ? items[activeIndex] : undefined;

  useEffect(() => {
    setZoomed(false);
  }, [activeItem?.fileId]);

  useEffect(() => {
    if (activeIndex === null) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setActiveIndex(null);
      if (e.key === "ArrowLeft" && activeIndex > 0) setActiveIndex(activeIndex - 1);
      if (e.key === "ArrowRight" && activeIndex < items.length - 1) setActiveIndex(activeIndex + 1);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [activeIndex, items.length]);

  const handleUnlock = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!password.trim()) return;
    setUnlocking(true);
    try {
      await unlockPublicAlbum(token, password);
      setPassword("");
      await queryClient.invalidateQueries({ queryKey: ["gallery", "public-album", token] });
    } catch (err) {
      toast.error("Wrong password", { description: userMessage(err) });
    } finally {
      setUnlocking(false);
    }
  };

  if (albumQuery.isLoading) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-background text-sm text-muted">
        Loading shared album…
      </div>
    );
  }

  if (albumQuery.isError || !album) {
    return (
      <div className="flex min-h-dvh flex-col items-center justify-center bg-background p-6 text-center">
        <p className="text-lg font-semibold">Shared album unavailable</p>
        <p className="mt-1 max-w-md text-sm text-muted">
          This share link may have expired, been revoked, or does not exist.
        </p>
      </div>
    );
  }

  if (album.requiresPassword && !album.unlocked) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-background p-4">
        <form
          onSubmit={(e) => void handleUnlock(e)}
          className="w-full max-w-sm space-y-4 rounded-2xl border border-border bg-surface p-6 shadow-xl"
        >
          <div className="flex items-center gap-3">
            <div className="flex size-10 items-center justify-center rounded-xl bg-accent/15 text-accent">
              <LockIcon className="size-5" />
            </div>
            <div className="min-w-0">
              <h1 className="truncate text-base font-semibold">{album.title}</h1>
              <p className="text-xs text-muted">This shared album is password protected.</p>
            </div>
          </div>
          <input
            type="password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder="Enter password…"
            className="w-full rounded-xl border border-border bg-background px-3.5 py-2 text-sm outline-none focus:border-accent"
          />
          <Button type="submit" variant="primary" className="w-full rounded-full" isDisabled={unlocking}>
            {unlocking ? "Unlocking…" : "Unlock Album"}
          </Button>
        </form>
      </div>
    );
  }

  return (
    <div className="min-h-dvh bg-background text-foreground">
      <header className="sticky top-0 z-20 border-b border-border bg-background/85 px-4 py-4 backdrop-blur-xl sm:px-8">
        <div className="mx-auto flex max-w-7xl flex-wrap items-baseline justify-between gap-2">
          <div>
            <h1 className="text-xl font-semibold tracking-tight">{album.title}</h1>
            {album.description && <p className="mt-0.5 text-sm text-muted">{album.description}</p>}
          </div>
          <span className="text-xs text-muted">
            {items.length} {items.length === 1 ? "item" : "items"} · Shared via Teldrive Gallery
          </span>
        </div>
      </header>

      <main className="mx-auto max-w-7xl px-4 py-6 sm:px-8">
        {items.length === 0 ? (
          <p className="py-16 text-center text-sm text-muted">This album has no photos or videos yet.</p>
        ) : (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
            {items.map((item, idx) => (
              <PublicTile key={item.fileId} token={token} item={item} onOpen={() => setActiveIndex(idx)} />
            ))}
          </div>
        )}
      </main>

      {/* Public Fullscreen Lightbox */}
      {activeIndex !== null && activeItem && (
        <div
          className="fixed inset-0 z-50 flex flex-col bg-black/95 text-white backdrop-blur-md"
          role="dialog"
          aria-modal="true"
        >
          <header className="flex h-14 shrink-0 items-center justify-between gap-3 border-b border-white/10 bg-black/60 px-3 sm:px-5">
            <div className="flex min-w-0 items-center gap-3">
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                className="text-white hover:bg-white/15"
                aria-label="Close"
                onPress={() => setActiveIndex(null)}
              >
                <CloseIcon className="size-5" />
              </Button>
              <div className="min-w-0">
                <p className="truncate text-sm font-medium">{activeItem.name}</p>
                <p className="truncate text-xs text-white/60">
                  {formatDayHeading(activeItem.takenAt)} · {formatBytes(activeItem.size)} ·{" "}
                  {activeIndex + 1} / {items.length}
                </p>
              </div>
            </div>
            {album.allowDownload && (
              <a
                href={publicAlbumContentUrl(token, activeItem.fileId, true)}
                download={activeItem.name}
                className="inline-flex items-center gap-1.5 rounded-full bg-white/15 px-3.5 py-1.5 text-xs font-medium text-white transition hover:bg-white/25"
              >
                <DownloadIcon className="size-3.5" />
                Download
              </a>
            )}
          </header>

          <div className="relative flex min-h-0 flex-1 items-center justify-center p-2 sm:p-6">
            {activeIndex > 0 && (
              <button
                type="button"
                aria-label="Previous"
                onClick={() => setActiveIndex(activeIndex - 1)}
                className="absolute left-3 top-1/2 z-20 flex size-11 -translate-y-1/2 items-center justify-center rounded-full bg-black/60 text-white hover:bg-black/85"
              >
                <ChevronLeftIcon className="size-5" />
              </button>
            )}

            {activeItem.mediaType === "video" ? (
              <video
                key={activeItem.fileId}
                src={publicAlbumContentUrl(token, activeItem.fileId, false)}
                controls
                autoPlay
                playsInline
                className="max-h-full max-w-full rounded-lg bg-black"
              />
            ) : (
              <div className="flex h-full w-full items-center justify-center overflow-auto">
                <img
                  key={activeItem.fileId}
                  src={
                    zoomed
                      ? publicAlbumContentUrl(token, activeItem.fileId, false)
                      : publicAlbumThumbUrl(token, activeItem.fileId, 1920)
                  }
                  alt={activeItem.name}
                  onClick={() => setZoomed((z) => !z)}
                  className={
                    zoomed
                      ? "max-h-none max-w-none cursor-zoom-out"
                      : "max-h-full max-w-full cursor-zoom-in rounded object-contain"
                  }
                />
              </div>
            )}

            {activeIndex < items.length - 1 && (
              <button
                type="button"
                aria-label="Next"
                onClick={() => setActiveIndex(activeIndex + 1)}
                className="absolute right-3 top-1/2 z-20 flex size-11 -translate-y-1/2 items-center justify-center rounded-full bg-black/60 text-white hover:bg-black/85"
              >
                <ChevronRightIcon className="size-5" />
              </button>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
