import { Button, cn } from "@heroui/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import {
  cancelTelegramImport,
  fetchImportStatus,
  listTelegramDialogs,
  startTelegramImport,
  type TelegramDialog,
} from "@/features/gallery/api";
import RefreshIcon from "~icons/gravity-ui/arrows-rotate-left";
import CloudArrowUpIcon from "~icons/gravity-ui/cloud-arrow-up-in";

export const Route = createFileRoute("/import")({
  component: TelegramImportPage,
});

const CHAT_TYPE_LABELS: Record<TelegramDialog["chatType"], string> = {
  saved: "Saved Messages",
  chat: "Group",
  supergroup: "Supergroup",
  channel: "Channel",
};

function TelegramImportPage() {
  const queryClient = useQueryClient();
  const [selected, setSelected] = useState<TelegramDialog | null>(null);
  const [folderName, setFolderName] = useState("");
  const [albumTitle, setAlbumTitle] = useState("");
  const [includePhotos, setIncludePhotos] = useState(true);
  const [includeVideos, setIncludeVideos] = useState(true);
  const [limit, setLimit] = useState<string>("");
  const [starting, setStarting] = useState(false);

  const dialogsQuery = useQuery({
    queryKey: ["gallery", "import", "dialogs"],
    queryFn: listTelegramDialogs,
  });

  const statusQuery = useQuery({
    queryKey: ["gallery", "import", "status"],
    queryFn: fetchImportStatus,
    refetchInterval: (query) => (query.state.data?.status === "running" ? 1500 : 8000),
  });

  const status = statusQuery.data;
  const isRunning = status?.status === "running";

  const handleSelectDialog = (dialog: TelegramDialog) => {
    setSelected(dialog);
    setFolderName(dialog.title);
    setAlbumTitle(dialog.title);
  };

  const handleStart = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selected) return;
    setStarting(true);
    try {
      const parsedLimit = Number.parseInt(limit, 10);
      await startTelegramImport({
        chatId: selected.chatId,
        chatType: selected.chatType,
        folderName: folderName.trim() || selected.title,
        albumTitle: albumTitle.trim() || undefined,
        limit: Number.isFinite(parsedLimit) && parsedLimit > 0 ? parsedLimit : undefined,
        includePhotos,
        includeVideos,
      });
      toast.success(`Started importing media from "${selected.title}"`);
      await queryClient.invalidateQueries({ queryKey: ["gallery", "import", "status"] });
    } catch (err) {
      toast.error("Could not start import", { description: userMessage(err) });
    } finally {
      setStarting(false);
    }
  };

  const handleCancel = async () => {
    try {
      await cancelTelegramImport();
      toast.info("Cancelling import…");
      await queryClient.invalidateQueries({ queryKey: ["gallery", "import", "status"] });
    } catch (err) {
      toast.error("Failed to cancel", { description: userMessage(err) });
    }
  };

  const dialogs = dialogsQuery.data ?? [];

  return (
    <div className="mx-auto max-w-5xl space-y-6 pb-12">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">Import from Telegram Group / Channel</h1>
          <p className="mt-1 text-sm text-muted">
            Pull existing photos and videos from your Telegram groups, supergroups, channels, or
            Saved Messages into your gallery. Already-imported messages are automatically skipped so
            you can re-sync anytime without duplicates.
          </p>
        </div>
        <Button
          size="sm"
          variant="ghost"
          isDisabled={dialogsQuery.isFetching}
          onPress={() => void dialogsQuery.refetch()}
        >
          <RefreshIcon className={cn("size-4", dialogsQuery.isFetching && "animate-spin")} />
          Refresh chats
        </Button>
      </div>

      {/* Live Import Job Status Banner */}
      {status && status.status !== "idle" && (
        <div
          className={cn(
            "rounded-2xl border p-4",
            status.status === "running"
              ? "border-accent/40 bg-accent/5"
              : status.status === "failed"
                ? "border-danger/40 bg-danger/10"
                : "border-border bg-surface",
          )}
        >
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <p className="text-sm font-semibold">
                {status.status === "running"
                  ? `Importing from "${status.chatTitle || "Telegram chat"}"…`
                  : `Last import (${status.chatTitle || "Telegram chat"}): ${status.status}`}
              </p>
              <p className="mt-1 text-xs text-muted">
                Scanned: <strong className="text-foreground">{status.scanned}</strong> · Imported:{" "}
                <strong className="text-foreground">{status.imported}</strong> · Skipped (already
                imported): <strong className="text-foreground">{status.skipped}</strong> · Failed:{" "}
                <strong className="text-foreground">{status.failed}</strong>
              </p>
              {status.lastError && (
                <p className="mt-1 text-xs text-danger">{status.lastError}</p>
              )}
            </div>
            <div className="flex items-center gap-2">
              {isRunning ? (
                <Button size="sm" variant="danger-soft" onPress={() => void handleCancel()}>
                  Cancel
                </Button>
              ) : (
                <>
                  {status.albumId && (
                    <Link
                      to="/albums/$albumId"
                      params={{ albumId: status.albumId }}
                      className="rounded-full bg-accent px-3.5 py-1.5 text-xs font-medium text-accent-foreground"
                    >
                      Open Album
                    </Link>
                  )}
                  <Link
                    to="/photos"
                    search={{
                      bookmarked: undefined,
                      archived: undefined,
                      place: undefined,
                      camera: undefined,
                    }}
                    className="rounded-full border border-border px-3.5 py-1.5 text-xs font-medium hover:bg-default/30"
                  >
                    View Photos
                  </Link>
                </>
              )}
            </div>
          </div>
        </div>
      )}

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-5">
        {/* Left: Dialog Picker */}
        <div className="space-y-2 lg:col-span-3">
          <h2 className="text-sm font-semibold">1. Choose your Telegram group or channel</h2>
          {dialogsQuery.isLoading ? (
            <div className="space-y-2">
              {Array.from({ length: 6 }).map((_, i) => (
                <div key={i} className="h-14 animate-pulse rounded-xl bg-default/30" />
              ))}
            </div>
          ) : dialogsQuery.isError ? (
            <div className="rounded-xl border border-danger/30 bg-danger/10 p-4 text-sm text-danger">
              Could not fetch Telegram groups: {userMessage(dialogsQuery.error)}
            </div>
          ) : dialogs.length === 0 ? (
            <div className="rounded-xl border border-dashed border-border p-8 text-center text-sm text-muted">
              No Telegram groups or channels found on this account.
            </div>
          ) : (
            <div className="max-h-[28rem] space-y-2 overflow-y-auto pr-1">
              {dialogs.map((d) => {
                const isSelected = selected?.chatId === d.chatId && selected?.chatType === d.chatType;
                return (
                  <button
                    key={`${d.chatType}-${d.chatId}`}
                    type="button"
                    onClick={() => handleSelectDialog(d)}
                    className={cn(
                      "flex w-full items-center justify-between gap-3 rounded-xl border px-4 py-3 text-left transition",
                      isSelected
                        ? "border-accent bg-accent/10"
                        : "border-border bg-surface hover:border-accent/40",
                    )}
                  >
                    <div className="min-w-0">
                      <p className="truncate text-sm font-medium text-foreground">{d.title}</p>
                      <p className="text-xs text-muted">
                        {CHAT_TYPE_LABELS[d.chatType]}
                        {d.username ? ` · @${d.username}` : ""}
                      </p>
                    </div>
                    {d.importedCount > 0 && (
                      <span className="shrink-0 rounded-full bg-default/40 px-2.5 py-0.5 text-xs font-medium text-muted">
                        {d.importedCount} synced
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          )}
        </div>

        {/* Right: Import Options */}
        <form
          onSubmit={(e) => void handleStart(e)}
          className="space-y-4 rounded-2xl border border-border bg-surface p-5 lg:col-span-2"
        >
          <h2 className="text-sm font-semibold">2. Import settings</h2>
          {!selected ? (
            <p className="py-6 text-sm text-muted">
              Select a Telegram group, supergroup, channel, or Saved Messages on the left to begin.
            </p>
          ) : (
            <>
              <div>
                <p className="text-xs text-muted">Selected source</p>
                <p className="text-sm font-semibold">{selected.title}</p>
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-muted">
                  Destination folder (inside /Imported/)
                </label>
                <input
                  type="text"
                  value={folderName}
                  onChange={(e) => setFolderName(e.target.value)}
                  className="w-full rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-muted">
                  Add imported media to Album (optional)
                </label>
                <input
                  type="text"
                  value={albumTitle}
                  onChange={(e) => setAlbumTitle(e.target.value)}
                  placeholder="Leave blank to skip album"
                  className="w-full rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
                />
              </div>
              <div className="flex flex-wrap gap-4 pt-1 text-sm">
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={includePhotos}
                    onChange={(e) => setIncludePhotos(e.target.checked)}
                  />
                  Photos
                </label>
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={includeVideos}
                    onChange={(e) => setIncludeVideos(e.target.checked)}
                  />
                  Videos
                </label>
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-muted">
                  Max new items this run (optional, blank = all)
                </label>
                <input
                  type="number"
                  min={1}
                  value={limit}
                  onChange={(e) => setLimit(e.target.value)}
                  placeholder="All new photos & videos"
                  className="w-full rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
                />
              </div>
              <Button
                type="submit"
                variant="primary"
                className="w-full rounded-full"
                isDisabled={isRunning || starting || (!includePhotos && !includeVideos)}
              >
                <CloudArrowUpIcon className="size-4" />
                {isRunning ? "Import in progress…" : "Start Import / Sync"}
              </Button>
              <p className="text-[11px] leading-relaxed text-muted">
                Videos &amp; files are copied server-side on Telegram (zero VPS bandwidth).
                Compressed group photos are preserved as JPEG documents. Your original Telegram
                group is never modified.
              </p>
            </>
          )}
        </form>
      </div>
    </div>
  );
}
