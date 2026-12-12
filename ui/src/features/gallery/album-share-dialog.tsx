import { Button } from "@heroui/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { QRCodeSVG } from "qrcode.react";
import { useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import { copyText } from "@/features/files/download";
import CopyIcon from "~icons/gravity-ui/copy";
import TrashIcon from "~icons/gravity-ui/trash-bin";
import CloseIcon from "~icons/gravity-ui/xmark";
import {
  type AlbumShare,
  createAlbumShare,
  fetchTunnelStatus,
  listAlbumShares,
  revokeAlbumShare,
} from "./api";

export function AlbumShareDialog({
  albumId,
  albumTitle,
  open,
  onClose,
}: {
  albumId: string;
  albumTitle: string;
  open: boolean;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const [password, setPassword] = useState("");
  const [allowDownload, setAllowDownload] = useState(true);
  const [expiresInHours, setExpiresInHours] = useState<number>(0);
  const [creating, setCreating] = useState(false);
  const [qrShareToken, setQrShareToken] = useState<string | null>(null);

  const sharesQuery = useQuery({
    queryKey: ["gallery", "album-shares", albumId],
    queryFn: () => listAlbumShares(albumId),
    enabled: open,
  });

  const tunnelQuery = useQuery({
    queryKey: ["gallery", "tunnel", "status"],
    queryFn: fetchTunnelStatus,
    enabled: open,
  });

  if (!open) return null;

  const baseUrl = (
    tunnelQuery.data?.effectivePublicUrl ||
    (typeof window !== "undefined" ? window.location.origin : "")
  ).replace(/\/+$/, "");

  const shareUrl = (token: string) => `${baseUrl}/share-album/${token}`;
  const isLocalOnly =
    tunnelQuery.data?.detectedProxy === "direct-local" &&
    !tunnelQuery.data?.running &&
    !tunnelQuery.data?.customPublicUrl;

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreating(true);
    try {
      const created = await createAlbumShare(albumId, {
        password: password.trim() || undefined,
        allowDownload,
        expiresInHours: expiresInHours > 0 ? expiresInHours : undefined,
      });
      setPassword("");
      setQrShareToken(created.token);
      await copyText(shareUrl(created.token)).catch(() => {});
      toast.success("Public album link created & copied!");
      await queryClient.invalidateQueries({ queryKey: ["gallery", "album-shares", albumId] });
    } catch (err) {
      toast.error("Failed to create share link", { description: userMessage(err) });
    } finally {
      setCreating(false);
    }
  };

  const handleRevoke = async (share: AlbumShare) => {
    try {
      await revokeAlbumShare(share.id);
      if (qrShareToken === share.token) setQrShareToken(null);
      toast.success("Share link revoked");
      await queryClient.invalidateQueries({ queryKey: ["gallery", "album-shares", albumId] });
    } catch (err) {
      toast.error("Could not revoke link", { description: userMessage(err) });
    }
  };

  const shares = sharesQuery.data ?? [];

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/65 p-4 backdrop-blur-sm"
      role="dialog"
      aria-modal="true"
      aria-label={`Share album ${albumTitle}`}
    >
      <div className="max-h-[90dvh] w-full max-w-lg overflow-y-auto rounded-2xl border border-border bg-surface p-5 shadow-2xl">
        <div className="flex items-start justify-between gap-3">
          <div>
            <h2 className="text-base font-semibold">Share Album: {albumTitle}</h2>
            <p className="mt-0.5 text-xs text-muted">
              Anyone with the link can browse photos &amp; stream videos without logging in.
            </p>
          </div>
          <Button isIconOnly size="sm" variant="ghost" aria-label="Close" onPress={onClose}>
            <CloseIcon className="size-4" />
          </Button>
        </div>

        {/* Effective Public URL Banner */}
        <div className="mt-4 rounded-xl border border-border bg-background/70 px-3.5 py-2.5 text-xs">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-muted">
              Share base URL: <strong className="text-foreground">{baseUrl}</strong>
            </span>
            <Link to="/tunnel" onClick={onClose} className="font-medium text-accent hover:underline">
              {isLocalOnly ? "Enable Public Tunnel →" : "Tunnel settings"}
            </Link>
          </div>
          {isLocalOnly && (
            <p className="mt-1 text-[11px] text-amber-500">
              Currently using localhost. Turn on Quick Tunnel (or deploy behind Traefik) so friends
              can open this link from their phones.
            </p>
          )}
        </div>

        {/* Create New Share Link Form */}
        <form onSubmit={(e) => void handleCreate(e)} className="mt-4 space-y-3 rounded-xl border border-border p-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-muted">
                Password (optional)
              </label>
              <input
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="No password"
                className="w-full rounded-xl border border-border bg-background px-3 py-1.5 text-sm outline-none focus:border-accent"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted">Expiration</label>
              <select
                value={expiresInHours}
                onChange={(e) => setExpiresInHours(Number(e.target.value))}
                className="w-full rounded-xl border border-border bg-background px-3 py-1.5 text-sm outline-none focus:border-accent"
              >
                <option value={0}>Never expires</option>
                <option value={24}>24 hours</option>
                <option value={168}>7 days</option>
                <option value={720}>30 days</option>
              </select>
            </div>
          </div>
          <div className="flex items-center justify-between gap-2 pt-1">
            <label className="flex items-center gap-2 text-xs font-medium">
              <input
                type="checkbox"
                checked={allowDownload}
                onChange={(e) => setAllowDownload(e.target.checked)}
              />
              Allow downloading original files
            </label>
            <Button type="submit" size="sm" variant="primary" isDisabled={creating}>
              {creating ? "Creating…" : "Create Share Link"}
            </Button>
          </div>
        </form>

        {/* Active Share Links */}
        <div className="mt-4 space-y-2.5">
          <h3 className="text-xs font-semibold uppercase tracking-wider text-muted">
            Active Links ({shares.length})
          </h3>
          {shares.length === 0 ? (
            <p className="py-3 text-center text-xs text-muted">No active share links yet.</p>
          ) : (
            shares.map((sh) => {
              const fullUrl = shareUrl(sh.token);
              const showQr = qrShareToken === sh.token;
              return (
                <div key={sh.id} className="space-y-2 rounded-xl border border-border p-3">
                  <div className="flex items-center justify-between gap-2">
                    <a
                      href={fullUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="min-w-0 flex-1 truncate text-xs font-medium text-accent hover:underline"
                    >
                      {fullUrl}
                    </a>
                    <div className="flex shrink-0 items-center gap-1">
                      <Button
                        size="sm"
                        variant="ghost"
                        onPress={() => {
                          void copyText(fullUrl).then(() => toast.success("Link copied!"));
                        }}
                      >
                        <CopyIcon className="size-3.5" />
                        Copy
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        onPress={() => setQrShareToken(showQr ? null : sh.token)}
                      >
                        QR
                      </Button>
                      <Button
                        isIconOnly
                        size="sm"
                        variant="ghost"
                        className="text-danger"
                        aria-label="Revoke share link"
                        onPress={() => void handleRevoke(sh)}
                      >
                        <TrashIcon className="size-3.5" />
                      </Button>
                    </div>
                  </div>
                  <div className="flex flex-wrap gap-2 text-[11px] text-muted">
                    <span>{sh.requiresPassword ? "Password protected" : "Public access"}</span>
                    <span>·</span>
                    <span>{sh.allowDownload ? "Downloads on" : "View only"}</span>
                    {sh.expiresAt && (
                      <>
                        <span>·</span>
                        <span>Expires {new Date(sh.expiresAt).toLocaleDateString()}</span>
                      </>
                    )}
                  </div>
                  {showQr && (
                    <div className="flex flex-col items-center gap-2 rounded-xl bg-white p-4 text-black">
                      <QRCodeSVG value={fullUrl} size={160} />
                      <p className="text-[11px] font-medium text-zinc-600">
                        Scan on phone to open shared album
                      </p>
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
