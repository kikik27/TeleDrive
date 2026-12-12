import { Button, cn } from "@heroui/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { useState } from "react";
import { toast } from "sonner";
import { userMessage } from "@/api/errors";
import { useFileActions } from "@/features/files/mutations";
import {
  type DuplicateGroup,
  fetchCameras,
  fetchDuplicates,
  fetchGalleryStats,
  fetchPlaces,
  formatBytes,
  mediaThumbUrl,
  type PlaceSummary,
  triggerGalleryIndex,
} from "@/features/gallery/api";
import RefreshIcon from "~icons/gravity-ui/arrows-rotate-left";
import GlobeIcon from "~icons/gravity-ui/globe";
import TrashIcon from "~icons/gravity-ui/trash-bin";

export const Route = createFileRoute("/explore")({
  component: ExplorePage,
});

function PlaceCard({ place }: { place: PlaceSummary }) {
  const [imgErr, setImgErr] = useState(false);
  const cover =
    place.coverFileId && !imgErr
      ? mediaThumbUrl(
          {
            fileId: place.coverFileId,
            name: place.coverName || "cover.jpg",
            mediaType: place.coverType || "photo",
            generation: 1,
          },
          480,
        )
      : "";

  return (
    <div className="group overflow-hidden rounded-2xl border border-border bg-surface transition hover:border-accent/40 hover:shadow-md">
      <Link
        to="/photos"
        search={{ bookmarked: undefined, archived: undefined, place: place.city, camera: undefined }}
        className="relative block aspect-[4/3] w-full overflow-hidden bg-default/25"
      >
        {cover ? (
          <img
            src={cover}
            alt={place.city}
            loading="lazy"
            onError={() => setImgErr(true)}
            className="size-full object-cover transition duration-300 group-hover:scale-105"
          />
        ) : (
          <div className="flex size-full items-center justify-center text-muted">
            <GlobeIcon className="size-10 opacity-40" />
          </div>
        )}
        <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/80 via-black/40 to-transparent p-3 text-white">
          <p className="truncate text-sm font-semibold">{place.city}</p>
          <p className="truncate text-[11px] text-white/75">
            {[place.region, place.country].filter(Boolean).join(", ")} · {place.itemCount} items
          </p>
        </div>
      </Link>
      {place.latitude !== undefined && place.longitude !== undefined && (
        <div className="flex items-center justify-between px-3 py-2 text-[11px] text-muted">
          <span>
            {place.latitude.toFixed(2)}, {place.longitude.toFixed(2)}
          </span>
          <a
            href={`https://www.openstreetmap.org/?mlat=${place.latitude}&mlon=${place.longitude}#map=12/${place.latitude}/${place.longitude}`}
            target="_blank"
            rel="noreferrer"
            className="font-medium text-accent hover:underline"
          >
            Map ↗
          </a>
        </div>
      )}
    </div>
  );
}

function ExplorePage() {
  const queryClient = useQueryClient();
  const fileActions = useFileActions();
  const [rescanning, setRescanning] = useState(false);
  const [cleaningKey, setCleaningKey] = useState<string | null>(null);

  const statsQuery = useQuery({
    queryKey: ["gallery", "stats"],
    queryFn: fetchGalleryStats,
    refetchInterval: (q) => ((q.state.data?.pendingIndex ?? 0) > 0 ? 4000 : false),
  });

  const pendingIndex = statsQuery.data?.pendingIndex ?? 0;

  const placesQuery = useQuery({
    queryKey: ["gallery", "places"],
    queryFn: fetchPlaces,
    refetchInterval: pendingIndex > 0 ? 6000 : false,
  });

  const camerasQuery = useQuery({
    queryKey: ["gallery", "cameras"],
    queryFn: fetchCameras,
    refetchInterval: pendingIndex > 0 ? 8000 : false,
  });

  const duplicatesQuery = useQuery({
    queryKey: ["gallery", "duplicates"],
    queryFn: fetchDuplicates,
  });

  const handleRescanGPS = async () => {
    setRescanning(true);
    try {
      const res = await triggerGalleryIndex(true);
      toast.success(
        `Queued ${res.rescanned ?? 0} existing media files for GPS & camera metadata scan in background.`,
      );
      await queryClient.invalidateQueries({ queryKey: ["gallery"] });
    } catch (err) {
      toast.error("Failed to trigger GPS rescan", { description: userMessage(err) });
    } finally {
      setRescanning(false);
    }
  };

  const handleTrashDuplicates = async (group: DuplicateGroup) => {
    // Keep the oldest/first original item, trash the extra copies
    const toTrash = group.items.slice(1).map((i) => i.fileId);
    if (toTrash.length === 0) return;
    setCleaningKey(group.key);
    try {
      await fileActions.bulkTrash(toTrash);
      toast.success(`Moved ${toTrash.length} duplicate file${toTrash.length === 1 ? "" : "s"} to Trash`);
      await queryClient.invalidateQueries({ queryKey: ["gallery"] });
    } catch (err) {
      toast.error("Failed to trash duplicates", { description: userMessage(err) });
    } finally {
      setCleaningKey(null);
    }
  };

  const places = placesQuery.data ?? [];
  const cameras = camerasQuery.data ?? [];
  const duplicates = duplicatesQuery.data ?? [];
  const totalSavings = duplicates.reduce((sum, d) => sum + d.savingsBytes, 0);

  return (
    <div className="mx-auto max-w-6xl space-y-10 pb-12">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">Explore</h1>
          <p className="mt-1 text-sm text-muted">
            Browse your memories by location, camera device, and clean up exact duplicate files.
          </p>
        </div>
        <Button
          size="sm"
          variant="secondary"
          className="rounded-full"
          isDisabled={rescanning}
          onPress={() => void handleRescanGPS()}
        >
          <RefreshIcon className={cn("size-4", (rescanning || pendingIndex > 0) && "animate-spin")} />
          {pendingIndex > 0 ? `Scanning (${pendingIndex} left)…` : "Scan Existing Media for GPS"}
        </Button>
      </div>

      {pendingIndex > 0 && (
        <div className="rounded-2xl border border-accent/30 bg-accent/10 px-4 py-3 text-xs text-foreground">
          <strong>Scanning media metadata &amp; GPS in background:</strong>{" "}
          <span>{pendingIndex} files remaining (photos are scanned first; this page refreshes automatically).</span>
        </div>
      )}

      {/* Places Section */}
      <section className="space-y-4">
        <div className="flex items-baseline justify-between">
          <div>
            <h2 className="text-base font-semibold">Places</h2>
            <p className="text-xs text-muted">
              Automatically grouped from EXIF photo GPS &amp; video location tags.
            </p>
          </div>
          <span className="text-xs text-muted">{places.length} locations</span>
        </div>

        {placesQuery.isLoading ? (
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <div key={i} className="aspect-[4/3] animate-pulse rounded-2xl bg-default/30" />
            ))}
          </div>
        ) : places.length === 0 ? (
          <div className="rounded-2xl border border-dashed border-border p-8 text-center text-sm text-muted">
            <GlobeIcon className="mx-auto mb-2 size-8 opacity-50" />
            <p className="font-medium text-foreground">No geolocated places indexed yet</p>
            <p className="mt-1 text-xs">
              Photos uploaded directly via Web Gallery (or sent as File/Document in Telegram) retain
              GPS coordinates. Click <strong>Scan Existing Media for GPS</strong> above to index
              existing files!
            </p>
          </div>
        ) : (
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4">
            {places.map((p) => (
              <PlaceCard key={`${p.city}-${p.country}`} place={p} />
            ))}
          </div>
        )}
      </section>

      {/* Cameras Section */}
      <section className="space-y-3">
        <h2 className="text-base font-semibold">Cameras &amp; Devices</h2>
        {cameras.length === 0 ? (
          <p className="text-xs text-muted">No camera EXIF models detected yet.</p>
        ) : (
          <div className="flex flex-wrap gap-2">
            {cameras.map((cam) => (
              <Link
                key={cam.model}
                to="/photos"
                search={{
                  bookmarked: undefined,
                  archived: undefined,
                  place: undefined,
                  camera: cam.model,
                }}
                className="inline-flex items-center gap-2 rounded-full border border-border bg-surface px-3.5 py-1.5 text-xs font-medium transition hover:border-accent hover:text-accent"
              >
                <span>{[cam.make, cam.model].filter(Boolean).join(" ")}</span>
                <span className="rounded-full bg-default/40 px-2 py-0.5 text-[10px] text-muted">
                  {cam.itemCount}
                </span>
              </Link>
            ))}
          </div>
        )}
      </section>

      {/* Duplicate Finder Section */}
      <section className="space-y-4">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <div>
            <h2 className="text-base font-semibold">Duplicate Media</h2>
            <p className="text-xs text-muted">
              Detects exact duplicate photos &amp; videos by BLAKE3 hash or identical name + size.
            </p>
          </div>
          {duplicates.length > 0 && (
            <span className="text-xs font-medium text-amber-500">
              {duplicates.length} duplicate groups · {formatBytes(totalSavings)} reclaimable
            </span>
          )}
        </div>

        {duplicatesQuery.isLoading ? (
          <div className="h-24 animate-pulse rounded-2xl bg-default/30" />
        ) : duplicates.length === 0 ? (
          <div className="rounded-2xl border border-border bg-surface p-6 text-center text-sm text-muted">
            No duplicate photos or videos found. Your library is clean!
          </div>
        ) : (
          <div className="space-y-3">
            {duplicates.map((grp) => (
              <div
                key={grp.key}
                className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-border bg-surface p-4"
              >
                <div className="flex min-w-0 items-center gap-3">
                  <div className="flex -space-x-2">
                    {grp.items.slice(0, 3).map((it) => (
                      <img
                        key={it.fileId}
                        src={mediaThumbUrl(it, 160)}
                        alt={it.name}
                        className="size-12 rounded-lg border-2 border-surface object-cover bg-default/30"
                      />
                    ))}
                  </div>
                  <div className="min-w-0">
                    <p className="truncate text-sm font-medium">{grp.items[0]?.name}</p>
                    <p className="text-xs text-muted">
                      {grp.items.length} copies · {formatBytes(grp.size)} each ·{" "}
                      {grp.reason === "exact_hash" ? "Exact hash match" : "Same name & size"}
                    </p>
                  </div>
                </div>
                <Button
                  size="sm"
                  variant="danger-soft"
                  isDisabled={cleaningKey === grp.key}
                  onPress={() => void handleTrashDuplicates(grp)}
                >
                  <TrashIcon className="size-3.5" />
                  Keep 1, Trash {grp.items.length - 1}
                </Button>
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
