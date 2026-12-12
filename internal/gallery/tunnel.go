package gallery

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	ErrCloudflaredMissing = errors.New("cloudflared binary is not installed on this host")
	ErrTunnelRunning      = errors.New("tunnel is already running")
	tryCloudflareRe       = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)
)

type TunnelStatus struct {
	// Active tunnel state
	Running        bool       `json:"running"`
	Mode           string     `json:"mode"` // "none" | "quick" | "token"
	TunnelURL      string     `json:"tunnelUrl,omitempty"`
	StartedAt      *time.Time `json:"startedAt,omitempty"`
	LastError      string     `json:"lastError,omitempty"`
	CloudflaredOK  bool       `json:"cloudflaredInstalled"`
	CloudflaredBin string     `json:"cloudflaredBin,omitempty"`

	// Auto-detected reverse proxy / public access from current HTTP request
	DetectedPublicURL string `json:"detectedPublicUrl,omitempty"`
	DetectedProxy     string `json:"detectedProxy"` // "direct-local" | "traefik" | "cloudflare" | "reverse-proxy" | "direct-public"
	RequestHost       string `json:"requestHost,omitempty"`
	RequestScheme     string `json:"requestScheme,omitempty"`

	// User-configured public base URL (optional override for Traefik/custom domain)
	CustomPublicURL string `json:"customPublicUrl,omitempty"`

	// Effective URL used when generating share links
	EffectivePublicURL string `json:"effectivePublicUrl"`

	// Security info
	AllowedUsersLocked bool `json:"allowedUsersLocked"`
	AllowedUsersCount  int  `json:"allowedUsersCount"`
}

type TunnelManager struct {
	listenAddr         string
	cloudflaredBin     string
	allowedUsersCount  int
	logger             *slog.Logger

	mu              sync.Mutex
	cmd             *exec.Cmd
	cancel          context.CancelFunc
	running         bool
	mode            string
	tunnelURL       string
	customPublicURL string
	startedAt       *time.Time
	lastError       string
}

func NewTunnelManager(listenAddr string, allowedUsersCount int, logger *slog.Logger) *TunnelManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &TunnelManager{
		listenAddr:        listenAddr,
		cloudflaredBin:    findCloudflared(),
		allowedUsersCount: allowedUsersCount,
		logger:            logger,
		mode:              "none",
	}
}

func findCloudflared() string {
	if p, err := exec.LookPath("cloudflared"); err == nil && p != "" {
		return p
	}
	candidates := []string{
		"/usr/local/bin/cloudflared",
		"/usr/bin/cloudflared",
		`C:\Program Files\cloudflared\cloudflared.exe`,
		`C:\Program Files (x86)\cloudflared\cloudflared.exe`,
	}
	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		candidates = append(candidates, filepath.Join(localApp, "Microsoft", "WinGet", "Links", "cloudflared.exe"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func (m *TunnelManager) localTargetURL() string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(m.listenAddr))
	if err != nil || port == "" {
		return "http://127.0.0.1:8080"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}

func (m *TunnelManager) SetCustomPublicURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		raw = strings.TrimRight(raw, "/")
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return ErrInvalidInput
		}
	}
	m.mu.Lock()
	m.customPublicURL = raw
	m.mu.Unlock()
	return nil
}

func (m *TunnelManager) StartQuick(ctx context.Context) (TunnelStatus, error) {
	return m.start(ctx, "quick", "", "")
}

func (m *TunnelManager) StartToken(ctx context.Context, token, publicURL string) (TunnelStatus, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return TunnelStatus{}, ErrInvalidInput
	}
	if publicURL != "" {
		if err := m.SetCustomPublicURL(publicURL); err != nil {
			return TunnelStatus{}, err
		}
	}
	return m.start(ctx, "token", token, publicURL)
}

func (m *TunnelManager) start(_ context.Context, mode, token, publicURL string) (TunnelStatus, error) {
	m.mu.Lock()
	if m.cloudflaredBin == "" {
		m.cloudflaredBin = findCloudflared()
	}
	bin := m.cloudflaredBin
	if bin == "" {
		m.mu.Unlock()
		return TunnelStatus{}, ErrCloudflaredMissing
	}
	if m.running {
		m.mu.Unlock()
		return TunnelStatus{}, ErrTunnelRunning
	}

	runCtx, cancel := context.WithCancel(context.Background())
	var args []string
	if mode == "token" {
		args = []string{"tunnel", "--no-autoupdate", "run", "--token", token}
	} else {
		args = []string{"tunnel", "--no-autoupdate", "--url", m.localTargetURL()}
	}

	cmd := exec.CommandContext(runCtx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		m.mu.Unlock()
		return TunnelStatus{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		m.mu.Unlock()
		return TunnelStatus{}, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		m.mu.Unlock()
		return TunnelStatus{}, fmt.Errorf("start cloudflared: %w", err)
	}

	now := time.Now().UTC()
	m.cmd = cmd
	m.cancel = cancel
	m.running = true
	m.mode = mode
	m.tunnelURL = strings.TrimRight(strings.TrimSpace(publicURL), "/")
	m.startedAt = &now
	m.lastError = ""
	m.mu.Unlock()

	urlFound := make(chan string, 1)
	scanPipe := func(r io.Reader) {
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := scanner.Text()
			if mode == "quick" {
				if match := tryCloudflareRe.FindString(line); match != "" {
					m.mu.Lock()
					if m.tunnelURL == "" {
						m.tunnelURL = match
						select {
						case urlFound <- match:
						default:
						}
					}
					m.mu.Unlock()
				}
			}
			if strings.Contains(strings.ToLower(line), "err") && strings.Contains(strings.ToLower(line), "failed") {
				m.mu.Lock()
				if m.lastError == "" {
					m.lastError = strings.TrimSpace(line)
				}
				m.mu.Unlock()
			}
		}
	}

	go scanPipe(stdout)
	go scanPipe(stderr)
	go func() {
		waitErr := cmd.Wait()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.cmd == cmd {
			m.running = false
			m.cmd = nil
			m.cancel = nil
			if mode == "quick" {
				m.tunnelURL = ""
			}
			if waitErr != nil && runCtx.Err() == nil {
				m.lastError = waitErr.Error()
			}
		}
	}()

	// Wait briefly (up to 12s) for quick tunnel URL so the UI receives it immediately.
	if mode == "quick" {
		select {
		case <-urlFound:
		case <-time.After(12 * time.Second):
		}
	}

	return m.Status(nil), nil
}

func (m *TunnelManager) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	cancel := m.cancel
	cmd := m.cmd
	m.running = false
	m.mode = "none"
	m.tunnelURL = ""
	m.cmd = nil
	m.cancel = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func (m *TunnelManager) Status(r *http.Request) TunnelStatus {
	m.mu.Lock()
	if m.cloudflaredBin == "" {
		m.cloudflaredBin = findCloudflared()
	}
	st := TunnelStatus{
		Running:            m.running,
		Mode:               m.mode,
		TunnelURL:          m.tunnelURL,
		StartedAt:          m.startedAt,
		LastError:          m.lastError,
		CloudflaredOK:      m.cloudflaredBin != "",
		CloudflaredBin:     m.cloudflaredBin,
		CustomPublicURL:    m.customPublicURL,
		AllowedUsersLocked: m.allowedUsersCount > 0,
		AllowedUsersCount:  m.allowedUsersCount,
	}
	m.mu.Unlock()

	if r != nil {
		detectedURL, proxyKind, scheme, host := detectPublicAccess(r)
		st.DetectedPublicURL = detectedURL
		st.DetectedProxy = proxyKind
		st.RequestScheme = scheme
		st.RequestHost = host
	}

	// Effective Public URL priority:
	// 1. User custom override (e.g. Traefik/custom domain explicitly pinned)
	// 2. Active Cloudflare Tunnel URL (quick or token)
	// 3. Auto-detected reverse proxy / public host URL
	// 4. Current request origin fallback
	switch {
	case st.CustomPublicURL != "":
		st.EffectivePublicURL = st.CustomPublicURL
	case st.Running && st.TunnelURL != "":
		st.EffectivePublicURL = st.TunnelURL
	case st.DetectedPublicURL != "":
		st.EffectivePublicURL = st.DetectedPublicURL
	case st.RequestHost != "":
		scheme := st.RequestScheme
		if scheme == "" {
			scheme = "http"
		}
		st.EffectivePublicURL = scheme + "://" + st.RequestHost
	default:
		st.EffectivePublicURL = m.localTargetURL()
	}

	return st
}

// detectPublicAccess inspects reverse-proxy headers (Traefik, Cloudflare, Nginx, Caddy)
// so deployments behind Traefik/Cloudflare automatically get public share URLs with zero config.
func detectPublicAccess(r *http.Request) (detectedURL, proxyKind, scheme, host string) {
	host = strings.TrimSpace(firstCSV(r.Header.Get("X-Forwarded-Host")))
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	scheme = strings.ToLower(strings.TrimSpace(firstCSV(r.Header.Get("X-Forwarded-Proto"))))
	if scheme == "" {
		if r.TLS != nil {
			scheme = "https"
		} else {
			scheme = "http"
		}
	}

	hasCF := r.Header.Get("CF-Ray") != "" || r.Header.Get("CF-Connecting-IP") != ""
	hasTraefik := r.Header.Get("X-Forwarded-Server") != "" ||
		strings.Contains(strings.ToLower(r.Header.Get("Via")), "traefik") ||
		(r.Header.Get("X-Forwarded-Port") != "" && r.Header.Get("X-Forwarded-Host") != "")
	hasProxy := r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Forwarded-Proto") != "" || r.Header.Get("X-Real-IP") != ""

	isLocalHost := isLocalAddress(host)

	switch {
	case hasCF:
		proxyKind = "cloudflare"
	case hasTraefik:
		proxyKind = "traefik"
	case hasProxy && !isLocalHost:
		proxyKind = "reverse-proxy"
	case !isLocalHost:
		proxyKind = "direct-public"
	default:
		proxyKind = "direct-local"
	}

	if host != "" && !isLocalHost {
		detectedURL = scheme + "://" + host
	}
	return detectedURL, proxyKind, scheme, host
}

func firstCSV(v string) string {
	if idx := strings.IndexByte(v, ','); idx >= 0 {
		return v[:idx]
	}
	return v
}

func isLocalAddress(hostport string) bool {
	h := strings.ToLower(strings.TrimSpace(hostport))
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(h, "[]")
	if h == "" || h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".local") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return false
}
