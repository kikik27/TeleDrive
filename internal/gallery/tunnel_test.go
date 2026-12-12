package gallery

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDetectPublicAccess(t *testing.T) {
	t.Run("traefik headers auto-detected", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/v1/gallery/tunnel/status", nil)
		req.Header.Set("X-Forwarded-Host", "gallery.example.com")
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-Port", "443")
		req.Header.Set("X-Forwarded-Server", "traefik-edge-1")

		gotURL, proxyKind, _, _ := detectPublicAccess(req)
		if proxyKind != "traefik" {
			t.Fatalf("proxyKind = %q, want traefik", proxyKind)
		}
		if gotURL != "https://gallery.example.com" {
			t.Fatalf("detectedURL = %q, want https://gallery.example.com", gotURL)
		}
	})

	t.Run("cloudflare tunnel headers auto-detected", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/v1/gallery/tunnel/status", nil)
		req.Host = "my-photos.trycloudflare.com"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("CF-Ray", "8abc123-SIN")

		gotURL, proxyKind, _, _ := detectPublicAccess(req)
		if proxyKind != "cloudflare" {
			t.Fatalf("proxyKind = %q, want cloudflare", proxyKind)
		}
		if gotURL != "https://my-photos.trycloudflare.com" {
			t.Fatalf("detectedURL = %q, want https://my-photos.trycloudflare.com", gotURL)
		}
	})

	t.Run("direct localhost stays local", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/v1/gallery/tunnel/status", nil)
		req.Host = "localhost:8080"

		gotURL, proxyKind, _, _ := detectPublicAccess(req)
		if proxyKind != "direct-local" {
			t.Fatalf("proxyKind = %q, want direct-local", proxyKind)
		}
		if gotURL != "" {
			t.Fatalf("detectedURL = %q, want empty", gotURL)
		}
	})
}
