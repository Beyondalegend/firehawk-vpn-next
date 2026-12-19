package smartdirect

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/curve25519"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// Profile describes a one-click Smart Direct protocol preset.
type Profile struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Category      string `json:"category"` // speed | anti-dpi | stable | cdn
	Protocol      string `json:"protocol"`
	Transport     string `json:"transport"`
	Security      string `json:"security"`
	Score         int    `json:"score"`
	DownloadScore int    `json:"downloadScore"`
	UploadScore   int    `json:"uploadScore"`
	PingLabel     string `json:"pingLabel"`
	DefaultRemark string `json:"defaultRemark"`
	Description   string `json:"description"`
	Recommended   bool   `json:"recommended"`
	NeedsDomain   bool   `json:"needsDomain"`
}

// Profiles returns the built-in Smart Direct protocol presets.
func Profiles() []Profile {
	return []Profile{
		{
			ID:            "vless-reality-tcp",
			Name:          "VLESS + Reality + TCP Vision Turbo",
			Category:      "speed",
			Protocol:      "vless",
			Transport:     "tcp",
			Security:      "reality",
			Score:         96,
			DownloadScore: 99,
			UploadScore:   99,
			PingLabel:     "very-low",
			DefaultRemark: "Firehawk-Vision",
			Description:   "XTLS-Vision over Reality with minimal CPU overhead and top throughput.",
			Recommended:   true,
		},
		{
			ID:            "vless-reality-xhttp",
			Name:          "VLESS + Reality + XHTTP (Auto)",
			Category:      "anti-dpi",
			Protocol:      "vless",
			Transport:     "xhttp",
			Security:      "reality",
			Score:         93,
			DownloadScore: 97,
			UploadScore:   98,
			PingLabel:     "low",
			DefaultRemark: "Firehawk-XHTTP",
			Description:   "Modern XHTTP transport in auto mode over Reality for strict DPI networks.",
		},
		{
			ID:            "vless-reality-grpc",
			Name:          "VLESS + Reality + gRPC",
			Category:      "stable",
			Protocol:      "vless",
			Transport:     "grpc",
			Security:      "reality",
			Score:         90,
			DownloadScore: 94,
			UploadScore:   95,
			PingLabel:     "good",
			DefaultRemark: "Firehawk-gRPC",
			Description:   "Multiplexed HTTP/2 gRPC streams over Reality for steady mobile links.",
		},
		{
			ID:            "trojan-reality-tcp",
			Name:          "Trojan + Reality + TCP",
			Category:      "stable",
			Protocol:      "trojan",
			Transport:     "tcp",
			Security:      "reality",
			Score:         88,
			DownloadScore: 95,
			UploadScore:   95,
			PingLabel:     "low",
			DefaultRemark: "Firehawk-Trojan",
			Description:   "Broad client compatibility with Reality TLS masking and low overhead.",
		},
		{
			ID:            "vless-ws-tls",
			Name:          "VLESS + WebSocket + TLS (CDN)",
			Category:      "cdn",
			Protocol:      "vless",
			Transport:     "ws",
			Security:      "tls",
			Score:         86,
			DownloadScore: 86,
			UploadScore:   85,
			PingLabel:     "medium",
			DefaultRemark: "Firehawk-WS-CDN",
			Description:   "Ideal behind Cloudflare or a reverse-proxied domain when direct IPs are blocked.",
			NeedsDomain:   true,
		},
	}
}

// LookupProfile finds a preset profile by ID.
func LookupProfile(id string) (Profile, bool) {
	for _, p := range Profiles() {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// GenerateX25519KeyPair produces a Reality-compatible Curve25519 key pair encoded
// in unpadded URL-safe base64 (matching `xray x25519`).
func GenerateX25519KeyPair() (privateKey, publicKey string, err error) {
	var priv [32]byte
	if _, err := rand.Read(priv[:]); err != nil {
		return "", "", err
	}
	priv[0] &= 248
	priv[31] &= 127
	priv[31] |= 64
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		return "", "", err
	}
	return base64.RawURLEncoding.EncodeToString(priv[:]), base64.RawURLEncoding.EncodeToString(pub), nil
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func randomAlnum(length int) (string, error) {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b), nil
}

// ApplyRequest describes the one-click Smart Direct provisioning input.
type ApplyRequest struct {
	ProfileID   string `json:"profileId"`
	Port        int    `json:"port"`
	SNI         string `json:"sni"`
	Remark      string `json:"remark"`
	ClientEmail string `json:"clientEmail"`
	QuotaGB     int64  `json:"quotaGB"`
	ExpiryDays  int    `json:"expiryDays"`
	ServerHost  string `json:"serverHost"`
	CertFile    string `json:"-"`
	KeyFile     string `json:"-"`
}

// BuiltConfig holds the constructed inbound model plus ready-to-share client info.
type BuiltConfig struct {
	Inbound     *model.Inbound
	Profile     Profile
	ClientEmail string
	ClientID    string // UUID for VLESS, password for Trojan
	SubID       string
	SNI         string
	PublicKey   string
	ShortID     string
	WSPath      string
	GRPCService string
	TLSMode     string
	ShareLink   string
}

// BuildInboundAndLink constructs a validated model.Inbound with one ready client
// and returns the exact client share link (vless:// or trojan://).
func BuildInboundAndLink(req ApplyRequest) (*BuiltConfig, error) {
	profile, ok := LookupProfile(strings.TrimSpace(req.ProfileID))
	if !ok {
		return nil, fmt.Errorf("unknown profile: %s", req.ProfileID)
	}
	if req.Port < 1 || req.Port > 65535 {
		return nil, fmt.Errorf("invalid port %d (must be 1..65535)", req.Port)
	}

	sni := strings.TrimSpace(req.SNI)
	if sni == "" {
		sni = DefaultSNIs[0]
	}
	if profile.Security == "reality" {
		validSNI, err := ValidateSNI(sni)
		if err != nil {
			return nil, err
		}
		sni = validSNI
	} else if profile.ID == "vless-ws-tls" {
		// Allow either domain SNI or explicit host for CDN mode.
		if sni != "" {
			if validSNI, err := ValidateSNI(sni); err == nil {
				sni = validSNI
			}
		}
	}

	remark := strings.TrimSpace(req.Remark)
	if remark == "" {
		remark = fmt.Sprintf("%s-%d", profile.DefaultRemark, req.Port)
	}
	if len(remark) > 64 {
		return nil, errors.New("remark must be 64 characters or fewer")
	}

	suffix, err := randomHex(3)
	if err != nil {
		return nil, err
	}
	clientEmail := strings.TrimSpace(req.ClientEmail)
	if clientEmail == "" {
		clientEmail = fmt.Sprintf("fh-%d-%s", req.Port, suffix)
	}
	if len(clientEmail) > 64 {
		return nil, errors.New("client email must be 64 characters or fewer")
	}

	subID, err := randomAlnum(16)
	if err != nil {
		return nil, err
	}

	var totalBytes int64
	if req.QuotaGB > 0 {
		totalBytes = req.QuotaGB * 1024 * 1024 * 1024
	}
	var expiryMs int64
	if req.ExpiryDays > 0 {
		expiryMs = time.Now().Add(time.Duration(req.ExpiryDays) * 24 * time.Hour).UnixMilli()
	}

	serverHost := strings.TrimSpace(req.ServerHost)
	if serverHost == "" {
		if profile.ID == "vless-ws-tls" && sni != "" {
			serverHost = sni
		} else {
			serverHost = "SERVER_IP"
		}
	}

	built := &BuiltConfig{
		Profile:     profile,
		ClientEmail: clientEmail,
		SubID:       subID,
		SNI:         sni,
	}

	var settingsMap map[string]any
	switch profile.Protocol {
	case "vless":
		uid := uuid.NewString()
		built.ClientID = uid
		clientObj := map[string]any{
			"id":         uid,
			"email":      clientEmail,
			"limitIp":    0,
			"totalGB":    totalBytes,
			"expiryTime": expiryMs,
			"enable":     true,
			"tgId":       0,
			"subId":      subID,
			"reset":      0,
		}
		if profile.ID == "vless-reality-tcp" {
			clientObj["flow"] = "xtls-rprx-vision"
		}
		settingsMap = map[string]any{
			"clients":    []any{clientObj},
			"decryption": "none",
			"fallbacks":  []any{},
		}
	case "trojan":
		pass, err := randomAlnum(20)
		if err != nil {
			return nil, err
		}
		built.ClientID = pass
		settingsMap = map[string]any{
			"clients": []any{
				map[string]any{
					"password":   pass,
					"email":      clientEmail,
					"limitIp":    0,
					"totalGB":    totalBytes,
					"expiryTime": expiryMs,
					"enable":     true,
					"tgId":       0,
					"subId":      subID,
					"reset":      0,
				},
			},
			"fallbacks": []any{},
		}
	default:
		return nil, fmt.Errorf("unsupported protocol: %s", profile.Protocol)
	}

	streamMap := map[string]any{
		"network": profile.Transport,
	}
	if profile.Security == "reality" {
		priv, pub, err := GenerateX25519KeyPair()
		if err != nil {
			return nil, err
		}
		sid, err := randomHex(4)
		if err != nil {
			return nil, err
		}
		built.PublicKey = pub
		built.ShortID = sid
		built.TLSMode = "reality"
		streamMap["security"] = "reality"
		streamMap["realitySettings"] = map[string]any{
			"show":        false,
			"xver":        0,
			"dest":        sni + ":443",
			"target":      sni + ":443",
			"serverNames": []string{sni},
			"privateKey":  priv,
			"shortIds":    []string{sid},
			"settings": map[string]any{
				"publicKey":   pub,
				"fingerprint": "chrome",
				"serverName":  "",
				"spiderX":     "/",
			},
		}
	}

	switch profile.Transport {
	case "tcp":
		streamMap["tcpSettings"] = map[string]any{
			"acceptProxyProtocol": false,
			"header":              map[string]any{"type": "none"},
		}
	case "xhttp":
		xhttpPath := "/fh-" + suffix
		built.WSPath = xhttpPath
		streamMap["xhttpSettings"] = map[string]any{
			"path": xhttpPath,
			"host": "",
			"mode": "auto",
		}
	case "grpc":
		svcName := "fh-grpc-" + suffix
		built.GRPCService = svcName
		streamMap["grpcSettings"] = map[string]any{
			"serviceName": svcName,
			"multiMode":   true,
			"authority":   "",
		}
	case "ws":
		wsPath := "/fh-ws-" + suffix
		built.WSPath = wsPath
		streamMap["wsSettings"] = map[string]any{
			"acceptProxyProtocol": false,
			"path":                wsPath,
			"headers":             map[string]any{},
		}
		if req.CertFile != "" && req.KeyFile != "" {
			built.TLSMode = "tls"
			streamMap["security"] = "tls"
			streamMap["tlsSettings"] = map[string]any{
				"serverName": sni,
				"certificates": []any{
					map[string]any{
						"certificateFile": req.CertFile,
						"keyFile":         req.KeyFile,
					},
				},
				"alpn": []string{"http/1.1"},
			}
		} else {
			built.TLSMode = "none (behind CDN/proxy)"
			streamMap["security"] = "none"
		}
	}

	sniffingMap := map[string]any{
		"enabled":      true,
		"destOverride": []string{"http", "tls", "quic", "fakedns"},
		"metadataOnly": false,
		"routeOnly":    false,
	}

	settingsJSON, err := json.Marshal(settingsMap)
	if err != nil {
		return nil, err
	}
	streamJSON, err := json.Marshal(streamMap)
	if err != nil {
		return nil, err
	}
	sniffingJSON, err := json.Marshal(sniffingMap)
	if err != nil {
		return nil, err
	}

	built.Inbound = &model.Inbound{
		Remark:         remark,
		Enable:         true,
		Listen:         "",
		Port:           req.Port,
		Protocol:       model.Protocol(profile.Protocol),
		Settings:       string(settingsJSON),
		StreamSettings: string(streamJSON),
		Sniffing:       string(sniffingJSON),
		TrafficReset:   "never",
	}
	built.ShareLink = buildShareLink(built, serverHost, req.Port, remark)
	return built, nil
}

func buildShareLink(b *BuiltConfig, host string, port int, remark string) string {
	q := url.Values{}
	q.Set("type", b.Profile.Transport)
	label := url.PathEscape(remark + "-" + b.ClientEmail)

	switch b.Profile.Security {
	case "reality":
		q.Set("security", "reality")
		q.Set("pbk", b.PublicKey)
		q.Set("fp", "chrome")
		q.Set("sni", b.SNI)
		q.Set("sid", b.ShortID)
		q.Set("spx", "/")
		if b.Profile.ID == "vless-reality-tcp" {
			q.Set("flow", "xtls-rprx-vision")
		}
		if b.Profile.Transport == "grpc" {
			q.Set("serviceName", b.GRPCService)
			q.Set("mode", "multi")
		}
		if b.Profile.Transport == "xhttp" {
			q.Set("path", b.WSPath)
			q.Set("mode", "auto")
		}
	default:
		if b.TLSMode == "tls" {
			q.Set("security", "tls")
			if b.SNI != "" {
				q.Set("sni", b.SNI)
			}
			q.Set("fp", "chrome")
		} else {
			q.Set("security", "none")
		}
		if b.Profile.Transport == "ws" {
			q.Set("path", b.WSPath)
			if b.SNI != "" {
				q.Set("host", b.SNI)
			}
		}
	}

	if b.Profile.Protocol == "trojan" {
		return fmt.Sprintf("trojan://%s@%s:%d?%s#%s", b.ClientID, host, port, q.Encode(), label)
	}
	return fmt.Sprintf("vless://%s@%s:%d?%s#%s", b.ClientID, host, port, q.Encode(), label)
}
