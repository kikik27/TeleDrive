import { Button, cn } from "@heroui/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { QRCodeSVG } from "qrcode.react";
import { useEffect, useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import { copyText } from "@/features/files/download";
import {
  fetchTunnelStatus,
  setCustomPublicUrl,
  startTunnel,
  stopTunnel,
} from "@/features/gallery/api";
import CopyIcon from "~icons/gravity-ui/copy";
import RefreshIcon from "~icons/gravity-ui/arrows-rotate-left";

export const Route = createFileRoute("/tunnel")({
  component: TunnelPage,
});

const PROXY_BADGE: Record<string, { label: string; tone: string }> = {
  traefik: { label: "Traefik Reverse Proxy Auto-Detected", tone: "bg-emerald-500/15 text-emerald-500 border-emerald-500/30" },
  cloudflare: { label: "Cloudflare Tunnel / Proxy Auto-Detected", tone: "bg-amber-500/15 text-amber-500 border-amber-500/30" },
  "reverse-proxy": { label: "Reverse Proxy Auto-Detected", tone: "bg-emerald-500/15 text-emerald-500 border-emerald-500/30" },
  "direct-public": { label: "Public Host Detected", tone: "bg-blue-500/15 text-blue-500 border-blue-500/30" },
  "direct-local": { label: "Localhost Only (Private)", tone: "bg-default/40 text-muted border-border" },
};

const TRAEFIK_SNIPPET = `labels:
  - "traefik.enable=true"
  - "traefik.http.routers.teldrive-gallery.rule=Host(\`gallery.yourdomain.com\`)"
  - "traefik.http.routers.teldrive-gallery.entrypoints=websecure"
  - "traefik.http.routers.teldrive-gallery.tls.certresolver=letsencrypt"
  - "traefik.http.services.teldrive-gallery.loadbalancer.server.port=8080"`;

function TunnelPage() {
  const queryClient = useQueryClient();
  const [mode, setMode] = useState<"quick" | "token">("quick");
  const [cfToken, setCfToken] = useState("");
  const [tokenPublicUrl, setTokenPublicUrl] = useState("");
  const [customUrl, setCustomUrl] = useState("");
  const [busy, setBusy] = useState(false);

  const statusQuery = useQuery({
    queryKey: ["gallery", "tunnel", "status"],
    queryFn: fetchTunnelStatus,
    refetchInterval: (q) => (q.state.data?.running ? 4000 : false),
  });

  const status = statusQuery.data;

  useEffect(() => {
    if (status?.customPublicUrl !== undefined && !customUrl) {
      setCustomUrl(status.customPublicUrl);
    }
  }, [status?.customPublicUrl]);

  const refreshStatus = async () => {
    await queryClient.invalidateQueries({ queryKey: ["gallery", "tunnel", "status"] });
  };

  const handleStart = async () => {
    setBusy(true);
    try {
      const next = await startTunnel({
        mode,
        token: mode === "token" ? cfToken.trim() : undefined,
        publicUrl: mode === "token" ? tokenPublicUrl.trim() || undefined : undefined,
      });
      toast.success(
        next.tunnelUrl
          ? `Tunnel live at ${next.tunnelUrl}`
          : "Tunnel started! Generating public URL…",
      );
      await refreshStatus();
    } catch (err) {
      toast.error("Failed to start tunnel", { description: userMessage(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleStop = async () => {
    setBusy(true);
    try {
      await stopTunnel();
      toast.info("Tunnel stopped");
      await refreshStatus();
    } catch (err) {
      toast.error("Failed to stop tunnel", { description: userMessage(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleSaveCustomUrl = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      await setCustomPublicUrl(customUrl.trim());
      toast.success(customUrl.trim() ? "Custom public URL saved" : "Reverted to auto-detection");
      await refreshStatus();
    } catch (err) {
      toast.error("Invalid URL", { description: userMessage(err) });
    } finally {
      setBusy(false);
    }
  };

  const badge = PROXY_BADGE[status?.detectedProxy ?? "direct-local"] ?? PROXY_BADGE["direct-local"];

  return (
    <div className="mx-auto max-w-4xl space-y-6 pb-12">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">Public Access &amp; Tunnel</h1>
          <p className="mt-1 text-sm text-muted">
            Automatically detects Traefik, Cloudflare, or reverse-proxy domains — or launch a
            1-click Cloudflare Tunnel right here so you can share albums &amp; photos publicly.
          </p>
        </div>
        <Button
          size="sm"
          variant="ghost"
          isDisabled={statusQuery.isFetching}
          onPress={() => void statusQuery.refetch()}
        >
          <RefreshIcon className={cn("size-4", statusQuery.isFetching && "animate-spin")} />
          Refresh
        </Button>
      </div>

      {/* Security Warning if allowed-users is empty */}
      {status && !status.allowedUsersLocked && (
        <div className="rounded-2xl border border-amber-500/35 bg-amber-500/10 p-4 text-xs leading-relaxed text-amber-600 dark:text-amber-300">
          <strong>Security tip before exposing publicly:</strong> Your{" "}
          <code>security.allowed-users</code> in <code>config.toml</code> is currently empty (open
          for local testing). Before publishing to the internet, set{" "}
          <code>allowed-users = [&quot;your_telegram_username&quot;]</code> so only you can log in
          while visitors can still view shared album links!
        </div>
      )}

      {/* Auto-Detected Status Card */}
      <section className="rounded-2xl border border-border bg-surface p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <span className={cn("inline-flex items-center rounded-full border px-3 py-1 text-xs font-semibold", badge.tone)}>
              {badge.label}
            </span>
            <p className="mt-3 text-xs text-muted">Effective Public URL used for Share Links</p>
            <div className="mt-1 flex flex-wrap items-center gap-2">
              <a
                href={status?.effectivePublicUrl || "#"}
                target="_blank"
                rel="noreferrer"
                className="text-base font-semibold text-accent hover:underline"
              >
                {status?.effectivePublicUrl || "Detecting…"}
              </a>
              {status?.effectivePublicUrl && (
                <Button
                  size="sm"
                  variant="ghost"
                  onPress={() => {
                    void copyText(status.effectivePublicUrl).then(() =>
                      toast.success("Public URL copied!"),
                    );
                  }}
                >
                  <CopyIcon className="size-3.5" />
                  Copy
                </Button>
              )}
            </div>
          </div>

          {status?.effectivePublicUrl && status.detectedProxy !== "direct-local" || status?.running ? (
            <div className="rounded-xl bg-white p-2.5 text-black shadow-sm">
              <QRCodeSVG value={status?.effectivePublicUrl || ""} size={96} />
            </div>
          ) : null}
        </div>
      </section>

      {/* 1-Click Built-in Cloudflare Tunnel */}
      <section className="space-y-4 rounded-2xl border border-border bg-surface p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-base font-semibold">1-Click Built-in Cloudflare Tunnel</h2>
            <p className="text-xs text-muted">
              Expose your gallery publicly via HTTPS without opening router/VPS ports or buying a
              domain.
            </p>
          </div>
          {status?.running && (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-emerald-500/15 px-3 py-1 text-xs font-semibold text-emerald-500">
              <span className="size-2 animate-pulse rounded-full bg-emerald-500" />
              Tunnel Live ({status.mode})
            </span>
          )}
        </div>

        {status && !status.cloudflaredInstalled ? (
          <div className="rounded-xl border border-dashed border-border bg-background/60 p-4 text-xs leading-relaxed">
            <p className="font-semibold text-foreground">
              <code>cloudflared</code> is not installed on this host yet.
            </p>
            <p className="mt-1 text-muted">
              In Docker (VPS), <code>cloudflared</code> is already bundled automatically in the
              image! On Windows, install it with 1 command then click Refresh:
            </p>
            <pre className="mt-2 overflow-x-auto rounded-lg bg-zinc-950 p-2.5 text-zinc-100">
              winget install --id Cloudflare.cloudflared
            </pre>
          </div>
        ) : (
          <>
            <div className="flex gap-2">
              <Button
                size="sm"
                variant={mode === "quick" ? "primary" : "ghost"}
                className="rounded-full"
                isDisabled={status?.running}
                onPress={() => setMode("quick")}
              >
                Quick Tunnel (Free, No Account)
              </Button>
              <Button
                size="sm"
                variant={mode === "token" ? "primary" : "ghost"}
                className="rounded-full"
                isDisabled={status?.running}
                onPress={() => setMode("token")}
              >
                Named Tunnel (Custom Domain Token)
              </Button>
            </div>

            {mode === "token" && !status?.running && (
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs font-medium text-muted">
                    Cloudflare Tunnel Token
                  </label>
                  <input
                    type="password"
                    value={cfToken}
                    onChange={(e) => setCfToken(e.target.value)}
                    placeholder="eyJhIjoi…"
                    className="w-full rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs font-medium text-muted">
                    Assigned Public Domain (for share links)
                  </label>
                  <input
                    type="url"
                    value={tokenPublicUrl}
                    onChange={(e) => setTokenPublicUrl(e.target.value)}
                    placeholder="https://photos.yourdomain.com"
                    className="w-full rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
                  />
                </div>
              </div>
            )}

            {status?.lastError && (
              <p className="text-xs text-danger">Last error: {status.lastError}</p>
            )}

            <div className="flex flex-wrap items-center gap-3">
              {status?.running ? (
                <Button size="sm" variant="danger-soft" isDisabled={busy} onPress={() => void handleStop()}>
                  Stop Tunnel
                </Button>
              ) : (
                <Button
                  size="sm"
                  variant="primary"
                  isDisabled={busy || (mode === "token" && !cfToken.trim())}
                  onPress={() => void handleStart()}
                >
                  {busy ? "Starting Tunnel…" : mode === "quick" ? "Start Quick Tunnel" : "Start Named Tunnel"}
                </Button>
              )}
              {status?.running && status.tunnelUrl && (
                <a
                  href={status.tunnelUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="text-xs font-medium text-accent hover:underline"
                >
                  Open {status.tunnelUrl} ↗
                </a>
              )}
            </div>
          </>
        )}
      </section>

      {/* Traefik / Reverse Proxy Override & Snippet */}
      <section className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <form
          onSubmit={(e) => void handleSaveCustomUrl(e)}
          className="space-y-3 rounded-2xl border border-border bg-surface p-5"
        >
          <h2 className="text-sm font-semibold">Custom Public Base URL (Optional Override)</h2>
          <p className="text-xs text-muted">
            Leave blank to auto-detect from Traefik / Cloudflare / browser host. Set explicitly if
            you want share links to always use a specific domain.
          </p>
          <input
            type="url"
            value={customUrl}
            onChange={(e) => setCustomUrl(e.target.value)}
            placeholder="https://gallery.yourdomain.com"
            className="w-full rounded-xl border border-border bg-background px-3 py-2 text-sm outline-none focus:border-accent"
          />
          <div className="flex gap-2">
            <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
              Save Override
            </Button>
            {status?.customPublicUrl && (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                isDisabled={busy}
                onPress={() => {
                  setCustomUrl("");
                  void setCustomPublicUrl("").then(() => {
                    toast.success("Reverted to auto-detection");
                    void refreshStatus();
                  });
                }}
              >
                Reset to Auto
              </Button>
            )}
          </div>
        </form>

        <div className="space-y-2.5 rounded-2xl border border-border bg-surface p-5">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold">Traefik Docker Labels (Auto-Detected)</h2>
            <Button
              size="sm"
              variant="ghost"
              onPress={() => {
                void copyText(TRAEFIK_SNIPPET).then(() => toast.success("Traefik labels copied!"));
              }}
            >
              <CopyIcon className="size-3.5" />
              Copy
            </Button>
          </div>
          <p className="text-xs text-muted">
            Already using Traefik on your VPS? Just add these labels in{" "}
            <code>docker-compose.gallery.yml</code> — Teldrive Gallery auto-detects Traefik headers
            automatically!
          </p>
          <pre className="overflow-x-auto rounded-xl bg-zinc-950 p-3 text-[11px] leading-relaxed text-zinc-100">
            {TRAEFIK_SNIPPET}
          </pre>
        </div>
      </section>
    </div>
  );
}
