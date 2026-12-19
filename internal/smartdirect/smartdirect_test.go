package smartdirect

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestValidateSNI(t *testing.T) {
	valid := map[string]string{
		"aws.amazon.com":          "aws.amazon.com",
		"https://DL.Google.com/":  "dl.google.com",
		"www.microsoft.com:443":   "www.microsoft.com",
		"cdn.cloudflare.net.":     "cdn.cloudflare.net",
	}
	for in, want := range valid {
		got, err := ValidateSNI(in)
		if err != nil {
			t.Errorf("ValidateSNI(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ValidateSNI(%q) = %q, want %q", in, got, want)
		}
	}

	invalid := []string{"", "1.1.1.1", "localhost", "-bad.example.com", "bad_.example.com", "a b.com"}
	for _, in := range invalid {
		if got, err := ValidateSNI(in); err == nil {
			t.Errorf("ValidateSNI(%q) expected error, got %q", in, got)
		}
	}
}

func TestGenerateX25519KeyPair(t *testing.T) {
	priv, pub, err := GenerateX25519KeyPair()
	if err != nil {
		t.Fatalf("GenerateX25519KeyPair failed: %v", err)
	}
	if len(priv) != 43 || len(pub) != 43 {
		t.Fatalf("unexpected key lengths: priv=%d pub=%d (want 43 base64url chars)", len(priv), len(pub))
	}
	if priv == pub {
		t.Fatal("private and public keys must differ")
	}
}

func TestBuildInboundAndLinkAllProfiles(t *testing.T) {
	for _, p := range Profiles() {
		t.Run(p.ID, func(t *testing.T) {
			built, err := BuildInboundAndLink(ApplyRequest{
				ProfileID:   p.ID,
				Port:        14443,
				SNI:         "aws.amazon.com",
				Remark:      "Test-" + p.ID,
				ClientEmail: "alice",
				QuotaGB:     50,
				ExpiryDays:  30,
				ServerHost:  "198.51.100.10",
			})
			if err != nil {
				t.Fatalf("BuildInboundAndLink(%s) error: %v", p.ID, err)
			}
			if built.Inbound == nil || !built.Inbound.Enable {
				t.Fatal("expected enabled inbound")
			}
			if !json.Valid([]byte(built.Inbound.Settings)) {
				t.Fatalf("invalid Settings JSON: %s", built.Inbound.Settings)
			}
			var parsedSettings struct {
				Clients []model.Client `json:"clients"`
			}
			if err := json.Unmarshal([]byte(built.Inbound.Settings), &parsedSettings); err != nil {
				t.Fatalf("Settings failed to unmarshal into []model.Client: %v", err)
			}
			if len(parsedSettings.Clients) != 1 || parsedSettings.Clients[0].Email != "alice" {
				t.Fatalf("unexpected parsed clients: %+v", parsedSettings.Clients)
			}
			if !json.Valid([]byte(built.Inbound.StreamSettings)) {
				t.Fatalf("invalid StreamSettings JSON: %s", built.Inbound.StreamSettings)
			}
			if !json.Valid([]byte(built.Inbound.Sniffing)) {
				t.Fatalf("invalid Sniffing JSON: %s", built.Inbound.Sniffing)
			}
			wantPrefix := p.Protocol + "://"
			if !strings.HasPrefix(built.ShareLink, wantPrefix) {
				t.Fatalf("share link %q missing prefix %q", built.ShareLink, wantPrefix)
			}
			if !strings.Contains(built.ShareLink, "198.51.100.10:14443") {
				t.Fatalf("share link %q missing host:port", built.ShareLink)
			}
			if p.Security == "reality" {
				if built.PublicKey == "" || built.ShortID == "" {
					t.Fatal("reality profile must populate PublicKey and ShortID")
				}
				if !strings.Contains(built.ShareLink, "security=reality") || !strings.Contains(built.ShareLink, "pbk=") {
					t.Fatalf("reality share link missing params: %s", built.ShareLink)
				}
			}
			if p.ID == "vless-reality-tcp" && !strings.Contains(built.ShareLink, "flow=xtls-rprx-vision") {
				t.Fatalf("tcp vision link missing flow param: %s", built.ShareLink)
			}
		})
	}
}
