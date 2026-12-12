import { createFileRoute } from "@tanstack/react-router";
import { TimelineGrid } from "@/features/gallery/timeline-grid";

export const Route = createFileRoute("/photos")({
  validateSearch: (search: Record<string, unknown>) => ({
    bookmarked: search.bookmarked === true || search.bookmarked === "true" ? true : undefined,
  }),
  component: PhotosPage,
});

function PhotosPage() {
  const { bookmarked } = Route.useSearch();
  return <TimelineGrid initialBookmarked={Boolean(bookmarked)} />;
}
