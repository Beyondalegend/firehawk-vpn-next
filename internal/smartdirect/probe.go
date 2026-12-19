package smartdirect

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultSNIs lists well-known TLS 1.3 / HTTP/2 endpoints commonly suitable for
// Reality handshakes. Operators can also supply any custom SNI to probe live.
var DefaultSNIs = []string{
	"aws.amazon.com",
	"dl.google.com",
	"www.microsoft.com",
	"www.apple.com",
	"www.cloudflare.com",
	"cdn.jsdelivr.net",
	"www.nvidia.com",
	"www.samsung.com",
	"www.amd.com",
	"www.yahoo.com",
}

// SNIProbeResult captures the outcome of a live TLS handshake probe.
type SNIProbeResult struct {
	Host       string `json:"host"`
	OK         bool   `json:"ok"`
	LatencyMs  int64  `json:"latencyMs"`
	TLSVersion string `json:"tlsVersion"`
	ALPN       string `json:"alpn"`
	Score      int    `json:"score"`
	Error      string `json:"error,omitempty"`
}

// ValidateSNI normalizes and checks a hostname intended for TLS SNI.
func ValidateSNI(raw string) (string, error) {
	host := strings.TrimSpace(strings.ToLower(raw))
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	if idx := strings.IndexAny(host, "/?#"); idx >= 0 {
		host = host[:idx]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return "", errors.New("SNI hostname must not be empty")
	}
	if len(host) > 253 {
		return "", errors.New("SNI hostname is too long")
	}
	if net.ParseIP(host) != nil {
		return "", errors.New("SNI must be a domain name, not an IP address")
	}
	if !strings.Contains(host, ".") {
		return "", errors.New("SNI must be a valid domain name")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", fmt.Errorf("invalid SNI hostname: %s", host)
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
				return "", fmt.Errorf("invalid character in SNI hostname: %s", host)
			}
		}
	}
	return host, nil
}

// ProbeSNI performs a real TCP+TLS handshake to host:443 and scores it for Reality.
func ProbeSNI(ctx context.Context, rawHost string, timeout time.Duration) SNIProbeResult {
	host, err := ValidateSNI(rawHost)
	if err != nil {
		return SNIProbeResult{Host: strings.TrimSpace(rawHost), OK: false, Error: err.Error()}
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	dialer := &net.Dialer{Timeout: timeout}
	rawConn, err := dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(host, "443"))
	if err != nil {
		return SNIProbeResult{Host: host, OK: false, Error: err.Error()}
	}
	defer func() { _ = rawConn.Close() }()

	if dl, ok := dialCtx.Deadline(); ok {
		_ = rawConn.SetDeadline(dl)
	}

	tlsConn := tls.Client(rawConn, &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"h2", "http/1.1"},
	})
	if err := tlsConn.HandshakeContext(dialCtx); err != nil {
		return SNIProbeResult{Host: host, OK: false, Error: err.Error()}
	}
	latency := time.Since(start).Milliseconds()
	state := tlsConn.ConnectionState()
	_ = tlsConn.Close()

	tlsVer := "unknown"
	switch state.Version {
	case tls.VersionTLS13:
		tlsVer = "TLS 1.3"
	case tls.VersionTLS12:
		tlsVer = "TLS 1.2"
	}
	alpn := state.NegotiatedProtocol
	if alpn == "" {
		alpn = "none"
	}

	score := 50
	if state.Version == tls.VersionTLS13 {
		score += 25
	}
	if alpn == "h2" {
		score += 15
	}
	switch {
	case latency <= 40:
		score += 10
	case latency <= 100:
		score += 7
	case latency <= 200:
		score += 4
	case latency > 500:
		score -= 10
	}
	if score > 100 {
		score = 100
	}
	if score < 0 {
		score = 0
	}

	return SNIProbeResult{
		Host:       host,
		OK:         true,
		LatencyMs:  latency,
		TLSVersion: tlsVer,
		ALPN:       alpn,
		Score:      score,
	}
}

// ScanSNIs probes DefaultSNIs (plus an optional custom SNI) concurrently and
// returns ranked results with reachable TLS 1.3 / h2 hosts first.
func ScanSNIs(ctx context.Context, customSNI string, timeout time.Duration) ([]SNIProbeResult, string) {
	seen := make(map[string]struct{}, len(DefaultSNIs)+1)
	var hosts []string
	if strings.TrimSpace(customSNI) != "" {
		if valid, err := ValidateSNI(customSNI); err == nil {
			seen[valid] = struct{}{}
			hosts = append(hosts, valid)
		} else {
			hosts = append(hosts, strings.TrimSpace(customSNI))
		}
	}
	for _, h := range DefaultSNIs {
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		hosts = append(hosts, h)
	}

	results := make([]SNIProbeResult, len(hosts))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Add(1)
		go func(idx int, host string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = SNIProbeResult{Host: host, OK: false, Error: "scan cancelled"}
				return
			}
			results[idx] = ProbeSNI(ctx, host, timeout)
		}(i, h)
	}
	wg.Wait()

	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if a.OK != b.OK {
			return a.OK
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.LatencyMs < b.LatencyMs
	})

	best := DefaultSNIs[0]
	for _, r := range results {
		if r.OK {
			best = r.Host
			break
		}
	}
	return results, best
}

// DetectPublicIPv4 performs a short best-effort lookup of the server's public IPv4.
func DetectPublicIPv4(ctx context.Context) string {
	endpoints := []string{
		"https://api.ipify.org",
		"https://ipv4.icanhazip.com",
	}
	client := &http.Client{Timeout: 2500 * time.Millisecond}
	for _, ep := range endpoints {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		ip := strings.TrimSpace(string(body))
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil {
			return ip
		}
	}
	return ""
}

// ReadTCPCongestion reads the kernel TCP congestion control algorithm (read-only).
func ReadTCPCongestion() string {
	data, err := os.ReadFile("/proc/sys/net/ipv4/tcp_congestion_control")
	if err != nil {
		return "unknown"
	}
	val := strings.TrimSpace(string(data))
	if val == "" {
		return "unknown"
	}
	return val
}

// SuggestFreePort returns the first candidate port not in usedPorts and not
// currently bound on this host.
func SuggestFreePort(usedPorts map[int]bool) int {
	candidates := []int{14443, 24443, 34443, 44443, 9443, 2083, 2087, 2053, 8443, 2096}
	for _, p := range candidates {
		if usedPorts[p] {
			continue
		}
		ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", fmt.Sprintf(":%d", p))
		if err == nil {
			_ = ln.Close()
			return p
		}
	}
	return 14443
}
