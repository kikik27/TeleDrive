import { createFileRoute, redirect } from "@tanstack/react-router";

export const Route = createFileRoute("/")({
  beforeLoad: () => {
    throw redirect({
      to: "/photos",
      search: {
        bookmarked: undefined,
        archived: undefined,
        place: undefined,
        camera: undefined,
      },
    });
  },
});
