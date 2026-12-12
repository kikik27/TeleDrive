import { createFileRoute } from "@tanstack/react-router";
import { TimelineGrid } from "@/features/gallery/timeline-grid";

export const Route = createFileRoute("/photos")({
  validateSearch: (search: Record<string, unknown>) => ({
    bookmarked: search.bookmarked === true || search.bookmarked === "true" ? true : undefined,
    archived: search.archived === true || search.archived === "true" ? true : undefined,
    place: typeof search.place === "string" && search.place.trim() ? search.place.trim() : undefined,
    camera: typeof search.camera === "string" && search.camera.trim() ? search.camera.trim() : undefined,
  }),
  component: PhotosPage,
});

function PhotosPage() {
  const { bookmarked, archived, place, camera } = Route.useSearch();
  return (
    <TimelineGrid
      initialBookmarked={Boolean(bookmarked)}
      initialArchived={Boolean(archived)}
      initialPlace={place}
      initialCamera={camera}
    />
  );
}
