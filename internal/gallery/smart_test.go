package gallery

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestParseISO6709Location(t *testing.T) {
	lat, lon, ok := ParseISO6709Location("-08.5069+115.2625+210.50/")
	if !ok {
		t.Fatal("expected valid ISO6709 location")
	}
	if math.Abs(lat-(-8.5069)) > 0.0001 || math.Abs(lon-115.2625) > 0.0001 {
		t.Fatalf("got (%v, %v), want (-8.5069, 115.2625)", lat, lon)
	}
	if _, _, ok := ParseISO6709Location("invalid"); ok {
		t.Fatal("expected invalid location to fail")
	}
}

func TestClusterSuggestedAlbumsSplitsByTimeAndLocation(t *testing.T) {
	ubud := "Ubud"
	bali := "Bali"
	bandung := "Bandung"
	jabar := "West Java"
	latBali, lonBali := -8.5069, 115.2625
	latBdg, lonBdg := -6.9175, 107.6191

	base := time.Date(2025, 8, 14, 10, 0, 0, 0, time.UTC)
	items := []MediaItem{
		// Cluster 1: 4 items in Ubud, Bali over 2 days
		{FileID: uuid.New(), MediaType: MediaTypePhoto, TakenAt: base, Latitude: &latBali, Longitude: &lonBali, LocationCity: &ubud, LocationRegion: &bali},
		{FileID: uuid.New(), MediaType: MediaTypePhoto, TakenAt: base.Add(3 * time.Hour), Latitude: &latBali, Longitude: &lonBali, LocationCity: &ubud, LocationRegion: &bali},
		{FileID: uuid.New(), MediaType: MediaTypeVideo, TakenAt: base.Add(24 * time.Hour), Latitude: &latBali, Longitude: &lonBali, LocationCity: &ubud, LocationRegion: &bali},
		{FileID: uuid.New(), MediaType: MediaTypePhoto, TakenAt: base.Add(30 * time.Hour), Latitude: &latBali, Longitude: &lonBali, LocationCity: &ubud, LocationRegion: &bali},
		// Cluster 2: 3 items in Bandung (same week, but > 150km away -> splits into separate trip!)
		{FileID: uuid.New(), MediaType: MediaTypePhoto, TakenAt: base.Add(40 * time.Hour), Latitude: &latBdg, Longitude: &lonBdg, LocationCity: &bandung, LocationRegion: &jabar},
		{FileID: uuid.New(), MediaType: MediaTypePhoto, TakenAt: base.Add(41 * time.Hour), Latitude: &latBdg, Longitude: &lonBdg, LocationCity: &bandung, LocationRegion: &jabar},
		{FileID: uuid.New(), MediaType: MediaTypePhoto, TakenAt: base.Add(42 * time.Hour), Latitude: &latBdg, Longitude: &lonBdg, LocationCity: &bandung, LocationRegion: &jabar},
	}

	suggestions := clusterSuggestedAlbums(items, map[string]struct{}{})
	if len(suggestions) != 2 {
		t.Fatalf("got %d suggestions, want 2: %+v", len(suggestions), suggestions)
	}
	if suggestions[0].SuggestedTitle != "Trip to Bandung, West Java" || suggestions[0].TotalCount != 3 {
		t.Fatalf("first (newest) suggestion = %+v", suggestions[0])
	}
	if suggestions[1].SuggestedTitle != "Trip to Ubud, Bali" || suggestions[1].PhotoCount != 3 || suggestions[1].VideoCount != 1 {
		t.Fatalf("second suggestion = %+v", suggestions[1])
	}
}
