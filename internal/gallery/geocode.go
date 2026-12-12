package gallery

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

type PlaceInfo struct {
	City    string
	Region  string
	Country string
}

// ReverseGeocoder resolves (lat, lon) to human-readable City/Region/Country names
// using a coarse ~1.1 km cache grid so hundreds of photos from the same trip only
// perform a single lightweight Nominatim HTTP lookup.
type ReverseGeocoder struct {
	client *http.Client

	mu       sync.Mutex
	cache    map[string]PlaceInfo
	lastCall time.Time
}

func NewReverseGeocoder() *ReverseGeocoder {
	return &ReverseGeocoder{
		client: &http.Client{Timeout: 8 * time.Second},
		cache:  make(map[string]PlaceInfo),
	}
}

func gridKey(lat, lon float64) string {
	return fmt.Sprintf("%.2f,%.2f", lat, lon)
}

func (g *ReverseGeocoder) Lookup(ctx context.Context, lat, lon float64) (PlaceInfo, bool) {
	if g == nil || math.IsNaN(lat) || math.IsNaN(lon) || (lat == 0 && lon == 0) {
		return PlaceInfo{}, false
	}
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return PlaceInfo{}, false
	}

	key := gridKey(lat, lon)
	g.mu.Lock()
	if cached, ok := g.cache[key]; ok {
		g.mu.Unlock()
		return cached, cached.City != "" || cached.Country != ""
	}
	// Polite Nominatim rate-limit (max 1 req / 1.1s)
	wait := time.Until(g.lastCall.Add(1100 * time.Millisecond))
	g.mu.Unlock()

	if wait > 0 {
		select {
		case <-ctx.Done():
			return PlaceInfo{}, false
		case <-time.After(wait):
		}
	}

	reqURL := fmt.Sprintf(
		"https://nominatim.openstreetmap.org/reverse?format=jsonv2&lat=%.5f&lon=%.5f&zoom=10&accept-language=en",
		lat, lon,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return PlaceInfo{}, false
	}
	req.Header.Set("User-Agent", "TeldriveGallery/1.0 (personal self-hosted photo gallery)")

	g.mu.Lock()
	g.lastCall = time.Now()
	g.mu.Unlock()

	resp, err := g.client.Do(req)
	if err != nil {
		return PlaceInfo{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return PlaceInfo{}, false
	}

	var payload struct {
		Address struct {
			City         string `json:"city"`
			Town         string `json:"town"`
			Village      string `json:"village"`
			Municipality string `json:"municipality"`
			County       string `json:"county"`
			State        string `json:"state"`
			Region       string `json:"region"`
			Country      string `json:"country"`
		} `json:"address"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return PlaceInfo{}, false
	}

	city := firstNonEmpty(
		payload.Address.City,
		payload.Address.Town,
		payload.Address.Village,
		payload.Address.Municipality,
		payload.Address.County,
		payload.Address.State,
	)
	region := firstNonEmpty(payload.Address.State, payload.Address.Region)
	country := strings.TrimSpace(payload.Address.Country)

	info := PlaceInfo{
		City:    cleanPlaceName(city),
		Region:  cleanPlaceName(region),
		Country: country,
	}

	g.mu.Lock()
	if len(g.cache) > 5000 {
		// Simple bound for 2 GB RAM VPS
		clear(g.cache)
	}
	g.cache[key] = info
	g.mu.Unlock()

	return info, info.City != "" || info.Country != ""
}

func cleanPlaceName(name string) string {
	s := strings.TrimSpace(name)
	for _, prefix := range []string{
		"Special Capital Region of ",
		"Special Region of ",
		"Daerah Khusus Ibukota ",
		"Daerah Istimewa ",
		"City of ",
		"Kabupaten ",
		"Kota ",
		"Province of ",
	} {
		if strings.HasPrefix(strings.ToLower(s), strings.ToLower(prefix)) {
			s = strings.TrimSpace(s[len(prefix):])
		}
	}
	return s
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// HaversineKm returns great-circle distance in kilometers between two GPS points.
func HaversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadiusKm = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthRadiusKm * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
