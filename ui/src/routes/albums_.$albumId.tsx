import { Button } from "@heroui/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import { deleteAlbum, getAlbum, updateAlbum } from "@/features/gallery/api";
import { AlbumShareDialog } from "@/features/gallery/album-share-dialog";
import { TimelineGrid } from "@/features/gallery/timeline-grid";
import ChevronLeftIcon from "~icons/gravity-ui/chevron-left";
import ShareIcon from "~icons/gravity-ui/arrow-shape-turn-up-right";
import TrashIcon from "~icons/gravity-ui/trash-bin";

export const Route = createFileRoute("/albums_/$albumId")({
  component: AlbumDetailPage,
});

function AlbumDetailPage() {
  const { albumId } = Route.useParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");
  const [descDraft, setDescDraft] = useState("");

  const albumQuery = useQuery({
    queryKey: ["gallery", "album", albumId],
    queryFn: () => getAlbum(albumId),
  });

  const album = albumQuery.data;

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!titleDraft.trim()) return;
    try {
      await updateAlbum(albumId, { title: titleDraft.trim(), description: descDraft.trim() });
      setEditing(false);
      toast.success("Album updated");
      await queryClient.invalidateQueries({ queryKey: ["gallery"] });
    } catch (err) {
      toast.error("Failed to update album", { description: userMessage(err) });
    }
  };

  const handleDelete = async () => {
    if (!album) return;
    if (!window.confirm(`Delete album "${album.title}"? Your original files in Telegram remain untouched.`)) {
      return;
    }
    try {
      await deleteAlbum(albumId);
      toast.success("Album deleted");
      await queryClient.invalidateQueries({ queryKey: ["gallery", "albums"] });
      await navigate({ to: "/albums" });
    } catch (err) {
      toast.error("Failed to delete album", { description: userMessage(err) });
    }
  };

  const header = (
    <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border pb-4">
      <div className="min-w-0 flex-1">
        <Link
          to="/albums"
          className="mb-2 inline-flex items-center gap-1 text-xs font-medium text-muted hover:text-foreground"
        >
          <ChevronLeftIcon className="size-3.5" />
          Back to Albums
        </Link>
        {editing ? (
          <form onSubmit={(e) => void handleSave(e)} className="mt-1 flex flex-wrap gap-2">
            <input
              type="text"
              value={titleDraft}
              onChange={(e) => setTitleDraft(e.target.value)}
              className="rounded-xl border border-border bg-background px-3 py-1.5 text-sm font-semibold outline-none focus:border-accent"
            />
            <input
              type="text"
              value={descDraft}
              onChange={(e) => setDescDraft(e.target.value)}
              placeholder="Description"
              className="rounded-xl border border-border bg-background px-3 py-1.5 text-sm outline-none focus:border-accent"
            />
            <Button type="submit" size="sm" variant="primary">
              Save
            </Button>
            <Button type="button" size="sm" variant="ghost" onPress={() => setEditing(false)}>
              Cancel
            </Button>
          </form>
        ) : (
          <>
            <h1 className="truncate text-xl font-semibold tracking-tight">
              {album?.title || "Loading album…"}
            </h1>
            {album?.description && <p className="mt-0.5 text-sm text-muted">{album.description}</p>}
            {album && (
              <p className="mt-1 text-xs text-muted">
                {album.itemCount} {album.itemCount === 1 ? "item" : "items"}
              </p>
            )}
          </>
        )}
      </div>

      {album && !editing && (
        <div className="flex items-center gap-2">
          <Button size="sm" variant="primary" className="rounded-full px-3.5" onPress={() => setShareOpen(true)}>
            <ShareIcon className="size-3.5" />
            Share Album
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onPress={() => {
              setTitleDraft(album.title);
              setDescDraft(album.description || "");
              setEditing(true);
            }}
          >
            Edit
          </Button>
          <Button size="sm" variant="ghost" className="text-danger" onPress={() => void handleDelete()}>
            <TrashIcon className="size-4" />
            Delete
          </Button>
        </div>
      )}
    </div>
  );

  return (
    <>
      <TimelineGrid albumId={albumId} headerSlot={header} />
      {album && (
        <AlbumShareDialog
          albumId={album.id}
          albumTitle={album.title}
          open={shareOpen}
          onClose={() => setShareOpen(false)}
        />
      )}
    </>
  );
}
