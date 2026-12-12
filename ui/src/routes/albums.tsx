import { Button } from "@heroui/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import {
  createAlbum,
  deleteAlbum,
  type GalleryAlbum,
  listAlbums,
  mediaThumbUrl,
} from "@/features/gallery/api";
import FolderIcon from "~icons/gravity-ui/folder";
import PlusIcon from "~icons/gravity-ui/plus";
import TrashIcon from "~icons/gravity-ui/trash-bin";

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

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim()) return;
    try {
      await createAlbum(title.trim(), description.trim());
      setTitle("");
      setDescription("");
      setCreating(false);
      toast.success("Album created");
      await queryClient.invalidateQueries({ queryKey: ["gallery", "albums"] });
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
      await queryClient.invalidateQueries({ queryKey: ["gallery", "albums"] });
    } catch (err) {
      toast.error("Could not delete album", { description: userMessage(err) });
    }
  };

  const albums = albumsQuery.data ?? [];

  return (
    <div className="space-y-6 pb-10">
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
            Create an album above or import a Telegram group to auto-create one.
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
          {albums.map((album) => (
            <AlbumCard key={album.id} album={album} onDelete={(a) => void handleDelete(a)} />
          ))}
        </div>
      )}
    </div>
  );
}
