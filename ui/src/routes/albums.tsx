import { Button } from "@heroui/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import {
  acceptAlbumSuggestion,
  type AlbumSuggestion,
  createAlbum,
  deleteAlbum,
  dismissAlbumSuggestion,
  fetchSuggestedAlbums,
  type GalleryAlbum,
  listAlbums,
  mediaThumbUrl,
} from "@/features/gallery/api";
import FolderIcon from "~icons/gravity-ui/folder";
import PlusIcon from "~icons/gravity-ui/plus";
import TrashIcon from "~icons/gravity-ui/trash-bin";
import CloseIcon from "~icons/gravity-ui/xmark";

export const Route = createFileRoute("/albums")({
  component: AlbumsPage,
});

function formatDateRange(earliest?: string, latest?: string): string {
  if (!earliest && !latest) return "Empty album";
  const fmt = new Intl.DateTimeFormat(undefined, { month: "short", year: "numeric" });
  const a = earliest ? fmt.format(new Date(earliest)) : "";
  const b = latest ? fmt.format(new Date(latest)) : "";
  if (a && b && a !== b) return `${a} – ${b}`;
  return b || a;
}

function SuggestionCard({
  suggestion,
  onAccept,
  onDismiss,
}: {
  suggestion: AlbumSuggestion;
  onAccept: (title: string) => Promise<void>;
  onDismiss: () => Promise<void>;
}) {
  const [title, setTitle] = useState(suggestion.suggestedTitle);
  const [busy, setBusy] = useState(false);

  const handleAccept = async () => {
    if (!title.trim()) return;
    setBusy(true);
    try {
      await onAccept(title.trim());
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col overflow-hidden rounded-2xl border border-accent/25 bg-surface shadow-sm transition hover:border-accent/50">
      {/* Fixed-height 2x2 Collage Preview (prevents portrait photos from stretching card height) */}
      <div className="relative h-44 w-full shrink-0 overflow-hidden bg-default/30">
        <div className="grid size-full grid-cols-2 grid-rows-2 gap-0.5">
          {Array.from({ length: 4 }).map((_, idx) => {
            const item = suggestion.previewItems[idx];
            if (!item) {
              return <div key={idx} className="min-h-0 min-w-0 bg-default/25" />;
            }
            return (
              <div key={item.fileId} className="min-h-0 min-w-0 overflow-hidden bg-default/30">
                <img
                  src={mediaThumbUrl(item, 320)}
                  alt={item.name}
                  loading="lazy"
                  className="size-full object-cover"
                />
              </div>
            );
          })}
        </div>
      </div>

      <div className="flex flex-1 flex-col gap-2 p-3.5">
        <div className="flex items-start justify-between gap-2">
          <input
            type="text"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            aria-label="Suggested album title"
            className="min-w-0 flex-1 rounded-lg border border-transparent bg-transparent px-1.5 py-0.5 text-sm font-semibold text-foreground outline-none hover:border-border focus:border-accent focus:bg-background"
          />
          <Button
            isIconOnly
            size="sm"
            variant="ghost"
            aria-label="Dismiss suggestion"
            className="shrink-0 text-muted hover:text-foreground"
            onPress={() => void onDismiss()}
          >
            <CloseIcon className="size-3.5" />
          </Button>
        </div>

        <p className="line-clamp-2 px-1.5 text-xs text-muted">
          {suggestion.totalCount} items ({suggestion.photoCount} photos
          {suggestion.videoCount > 0 ? `, ${suggestion.videoCount} videos` : ""})
          {suggestion.locationLabel ? ` · ${suggestion.locationLabel}` : ""}
        </p>

        <div className="mt-auto pt-2">
          <Button
            size="sm"
            variant="primary"
            className="w-full rounded-full"
            isDisabled={busy || !title.trim()}
            onPress={() => void handleAccept()}
          >
            <PlusIcon className="size-3.5" />
            {busy ? "Creating…" : "Create Album"}
          </Button>
        </div>
      </div>
    </div>
  );
}

function AlbumCard({
  album,
  onDelete,
}: {
  album: GalleryAlbum;
  onDelete: (album: GalleryAlbum) => void;
}) {
  const [imgError, setImgError] = useState(false);
  const coverUrl =
    album.coverFileId && !imgError
      ? mediaThumbUrl(
          {
            fileId: album.coverFileId,
            name: album.coverName || "cover.jpg",
            mediaType: album.coverType || "photo",
            generation: 1,
          },
          480,
        )
      : "";

  return (
    <div className="group relative flex flex-col overflow-hidden rounded-2xl border border-border bg-surface transition hover:border-accent/40 hover:shadow-md">
      <Link
        to="/albums/$albumId"
        params={{ albumId: album.id }}
        className="block aspect-[4/3] w-full overflow-hidden bg-default/25"
      >
        {coverUrl ? (
          <img
            src={coverUrl}
            alt={album.title}
            loading="lazy"
            onError={() => setImgError(true)}
            className="size-full object-cover transition duration-300 group-hover:scale-105"
          />
        ) : (
          <div className="flex size-full items-center justify-center text-muted">
            <FolderIcon className="size-12 opacity-40" />
          </div>
        )}
      </Link>
      <div className="flex items-start justify-between gap-2 p-3.5">
        <Link to="/albums/$albumId" params={{ albumId: album.id }} className="min-w-0 flex-1">
          <h3 className="truncate text-sm font-semibold text-foreground">{album.title}</h3>
          <p className="mt-0.5 text-xs text-muted">
            {album.itemCount} {album.itemCount === 1 ? "item" : "items"} ·{" "}
            {formatDateRange(album.earliestAt, album.latestAt)}
          </p>
        </Link>
        <Button
          isIconOnly
          size="sm"
          variant="ghost"
          aria-label={`Delete album ${album.title}`}
          className="text-muted opacity-0 transition hover:text-danger group-hover:opacity-100"
          onPress={() => onDelete(album)}
        >
          <TrashIcon className="size-4" />
        </Button>
      </div>
    </div>
  );
}

function AlbumsPage() {
  const queryClient = useQueryClient();
  const [creating, setCreating] = useState(false);
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");

  const albumsQuery = useQuery({
    queryKey: ["gallery", "albums"],
    queryFn: listAlbums,
  });

  const suggestionsQuery = useQuery({
    queryKey: ["gallery", "suggestions"],
    queryFn: fetchSuggestedAlbums,
  });

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim()) return;
    try {
      await createAlbum(title.trim(), description.trim());
      setTitle("");
      setDescription("");
      setCreating(false);
      toast.success("Album created");
      await queryClient.invalidateQueries({ queryKey: ["gallery"] });
    } catch (err) {
      toast.error("Could not create album", { description: userMessage(err) });
    }
  };

  const handleDelete = async (album: GalleryAlbum) => {
    if (!window.confirm(`Delete album "${album.title}"? Photos and videos inside will stay safe in your gallery.`)) {
      return;
    }
    try {
      await deleteAlbum(album.id);
      toast.success(`Deleted album "${album.title}"`);
      await queryClient.invalidateQueries({ queryKey: ["gallery"] });
    } catch (err) {
      toast.error("Could not delete album", { description: userMessage(err) });
    }
  };

  const handleAcceptSuggestion = async (suggestion: AlbumSuggestion, customTitle: string) => {
    try {
      await acceptAlbumSuggestion({
        title: customTitle,
        description: suggestion.locationLabel ? `Auto-grouped trip in ${suggestion.locationLabel}` : "",
        fileIds: suggestion.fileIds,
      });
      toast.success(`Created album "${customTitle}" with ${suggestion.totalCount} items!`);
      await queryClient.invalidateQueries({ queryKey: ["gallery"] });
    } catch (err) {
      toast.error("Could not create suggested album", { description: userMessage(err) });
    }
  };

  const handleDismissSuggestion = async (clusterKey: string) => {
    try {
      await dismissAlbumSuggestion(clusterKey);
      await queryClient.invalidateQueries({ queryKey: ["gallery", "suggestions"] });
    } catch (err) {
      toast.error("Could not dismiss suggestion", { description: userMessage(err) });
    }
  };

  const albums = albumsQuery.data ?? [];
  const suggestions = suggestionsQuery.data ?? [];

  return (
    <div className="space-y-8 pb-10">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">Albums</h1>
          <p className="text-sm text-muted">
            Organize trips and events without duplicating files in Telegram.
          </p>
        </div>
        <Button
          size="sm"
          variant="primary"
          className="rounded-full px-4"
          onPress={() => setCreating((v) => !v)}
        >
          <PlusIcon className="size-4" />
          New Album
        </Button>
      </div>

      {creating && (
        <form
          onSubmit={(e) => void handleCreate(e)}
          className="flex flex-wrap items-end gap-3 rounded-2xl border border-border bg-surface p-4"
        >
          <div className="min-w-48 flex-1">
            <label className="mb-1 block text-xs font-medium text-muted">Album title</label>
            <input
              type="text"
              required
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="e.g. Liburan Bali 2026"
              className="w-full rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
            />
          </div>
          <div className="min-w-48 flex-1">
            <label className="mb-1 block text-xs font-medium text-muted">Description (optional)</label>
            <input
              type="text"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Short note…"
              className="w-full rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
            />
          </div>
          <div className="flex gap-2">
            <Button type="submit" size="sm" variant="primary" isDisabled={!title.trim()}>
              Create
            </Button>
            <Button type="button" size="sm" variant="ghost" onPress={() => setCreating(false)}>
              Cancel
            </Button>
          </div>
        </form>
      )}

      {/* Smart Suggested Albums (Auto-Clustered Trips & Moments) */}
      {suggestions.length > 0 && (
        <section className="space-y-3">
          <div>
            <h2 className="text-sm font-semibold tracking-tight">
              Suggested Trips &amp; Moments ({suggestions.length})
            </h2>
            <p className="text-xs text-muted">
              Automatically grouped by date &amp; GPS location from media not yet in any album. Edit
              the title or click Create Album!
            </p>
          </div>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
            {suggestions.map((s) => (
              <SuggestionCard
                key={s.clusterKey}
                suggestion={s}
                onAccept={(t) => handleAcceptSuggestion(s, t)}
                onDismiss={() => handleDismissSuggestion(s.clusterKey)}
              />
            ))}
          </div>
        </section>
      )}

      {/* Existing Albums */}
      <section className="space-y-3">
        {suggestions.length > 0 && (
          <h2 className="text-sm font-semibold tracking-tight">Your Albums ({albums.length})</h2>
        )}
        {albumsQuery.isLoading ? (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {Array.from({ length: 8 }).map((_, i) => (
              <div key={i} className="aspect-[4/3] animate-pulse rounded-2xl bg-default/30" />
            ))}
          </div>
        ) : albums.length === 0 ? (
          <div className="rounded-2xl border border-dashed border-border py-16 text-center">
            <FolderIcon className="mx-auto mb-2 size-10 text-muted opacity-60" />
            <p className="text-base font-semibold">No albums yet</p>
            <p className="mt-1 text-sm text-muted">
              Accept a suggested album above, create one manually, or import a Telegram group.
            </p>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {albums.map((album) => (
              <AlbumCard key={album.id} album={album} onDelete={(a) => void handleDelete(a)} />
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
