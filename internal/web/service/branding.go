package service

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	settingSubBrandLogo  = "subBrandLogo"
	settingSubBrandColor = "subBrandColor"
	settingDomainPanel   = "brandDomainPanel"
	settingDomainSub     = "brandDomainSub"
	settingDomainResell  = "brandDomainReseller"

	maxBrandLogoLen = 350000 // ~256 KiB binary as base64 data URI
)

var (
	hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	// Explicitly allow only raster image data URIs (no SVG) to prevent stored XSS.
	allowedLogoPrefix = []string{
		"data:image/png;base64,",
		"data:image/jpeg;base64,",
		"data:image/webp;base64,",
	}
)

// ShopBranding holds configurable subscription portal branding stored in settings.
type ShopBranding struct {
	Title       string `json:"title"`
	Announce    string `json:"announce"`
	SupportURL  string `json:"supportUrl"`
	Logo        string `json:"logo"`
	AccentColor string `json:"accentColor"`
}

// BrandDomains holds operator-configured domain names per panel role.
type BrandDomains struct {
	Panel    string `json:"panel"`
	Sub      string `json:"sub"`
	Reseller string `json:"reseller"`
}

// CertStatus summarizes an X.509 certificate currently configured on disk.
type CertStatus struct {
	Configured bool     `json:"configured"`
	CertFile   string   `json:"certFile,omitempty"`
	KeyFile    string   `json:"keyFile,omitempty"`
	Subject    string   `json:"subject,omitempty"`
	Issuer     string   `json:"issuer,omitempty"`
	DNSNames   []string `json:"dnsNames,omitempty"`
	NotAfter   string   `json:"notAfter,omitempty"`
	DaysLeft   int      `json:"daysLeft,omitempty"`
	Error      string   `json:"error,omitempty"`
}

func (s *SettingService) GetSubBrandLogo() string {
	v, err := s.getString(settingSubBrandLogo)
	if err != nil {
		return ""
	}
	return v
}

func (s *SettingService) GetSubBrandColor() string {
	v, err := s.getString(settingSubBrandColor)
	if err != nil || !hexColorRe.MatchString(v) {
		return "#ff6b00"
	}
	return v
}

func (s *SettingService) GetShopBranding() ShopBranding {
	title, _ := s.GetSubTitle()
	announce, _ := s.GetSubAnnounce()
	support, _ := s.GetSubSupportUrl()
	return ShopBranding{
		Title:       title,
		Announce:    announce,
		SupportURL:  support,
		Logo:        s.GetSubBrandLogo(),
		AccentColor: s.GetSubBrandColor(),
	}
}

func ValidateBrandLogo(logo string) (string, error) {
	logo = strings.TrimSpace(logo)
	if logo == "" {
		return "", nil
	}
	if len(logo) > maxBrandLogoLen {
		return "", errors.New("logo must be 256 KB or smaller")
	}
	for _, p := range allowedLogoPrefix {
		if strings.HasPrefix(logo, p) {
			return logo, nil
		}
	}
	if strings.HasPrefix(logo, "https://") || strings.HasPrefix(logo, "http://") {
		return logo, nil
	}
	return "", errors.New("logo must be a PNG/JPEG/WebP data URI or HTTP(S) URL (SVG is disabled for security)")
}

func ValidateBrandColor(color string) (string, error) {
	color = strings.TrimSpace(color)
	if color == "" {
		return "#ff6b00", nil
	}
	if !hexColorRe.MatchString(color) {
		return "", errors.New("accent color must be a 6-digit hex color like #ff6b00")
	}
	return strings.ToLower(color), nil
}

func ValidateDomainName(raw string) (string, error) {
	d := strings.TrimSpace(strings.ToLower(raw))
	if d == "" {
		return "", nil
	}
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	if idx := strings.IndexAny(d, "/?#"); idx >= 0 {
		d = d[:idx]
	}
	if h, _, err := net.SplitHostPort(d); err == nil {
		d = h
	}
	d = strings.TrimSuffix(d, ".")
	if len(d) > 253 {
		return "", errors.New("domain is too long")
	}
	if ip := net.ParseIP(d); ip != nil {
		return d, nil
	}
	if !strings.Contains(d, ".") {
		return "", errors.New("domain must contain a dot (or be an IP address)")
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", errors.New("invalid domain label")
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return "", errors.New("invalid character in domain name")
			}
		}
	}
	return d, nil
}

func (s *SettingService) SaveShopBranding(in ShopBranding) (ShopBranding, error) {
	logo, err := ValidateBrandLogo(in.Logo)
	if err != nil {
		return ShopBranding{}, err
	}
	color, err := ValidateBrandColor(in.AccentColor)
	if err != nil {
		return ShopBranding{}, err
	}
	support := strings.TrimSpace(in.SupportURL)
	if support != "" && !strings.HasPrefix(support, "https://") && !strings.HasPrefix(support, "http://") {
		return ShopBranding{}, errors.New("support URL must start with https:// or http://")
	}
	title := strings.TrimSpace(in.Title)
	if len(title) > 120 {
		return ShopBranding{}, errors.New("title must be 120 characters or fewer")
	}
	announce := strings.TrimSpace(in.Announce)
	if len(announce) > 500 {
		return ShopBranding{}, errors.New("announcement must be 500 characters or fewer")
	}

	if err := s.saveSetting("subTitle", title); err != nil {
		return ShopBranding{}, err
	}
	if err := s.saveSetting("subAnnounce", announce); err != nil {
		return ShopBranding{}, err
	}
	if err := s.saveSetting("subSupportUrl", support); err != nil {
		return ShopBranding{}, err
	}
	if err := s.saveSetting(settingSubBrandLogo, logo); err != nil {
		return ShopBranding{}, err
	}
	if err := s.saveSetting(settingSubBrandColor, color); err != nil {
		return ShopBranding{}, err
	}
	return ShopBranding{
		Title:       title,
		Announce:    announce,
		SupportURL:  support,
		Logo:        logo,
		AccentColor: color,
	}, nil
}

func (s *SettingService) GetBrandDomains() BrandDomains {
	p, _ := s.getString(settingDomainPanel)
	sub, _ := s.getString(settingDomainSub)
	if sub == "" {
		sub, _ = s.GetSubDomain()
	}
	res, _ := s.getString(settingDomainResell)
	return BrandDomains{Panel: p, Sub: sub, Reseller: res}
}

func (s *SettingService) SaveBrandDomains(in BrandDomains) (BrandDomains, error) {
	p, err := ValidateDomainName(in.Panel)
	if err != nil {
		return BrandDomains{}, err
	}
	sub, err := ValidateDomainName(in.Sub)
	if err != nil {
		return BrandDomains{}, err
	}
	res, err := ValidateDomainName(in.Reseller)
	if err != nil {
		return BrandDomains{}, err
	}
	if err := s.saveSetting(settingDomainPanel, p); err != nil {
		return BrandDomains{}, err
	}
	if err := s.saveSetting(settingDomainSub, sub); err != nil {
		return BrandDomains{}, err
	}
	if err := s.saveSetting(settingDomainResell, res); err != nil {
		return BrandDomains{}, err
	}
	return BrandDomains{Panel: p, Sub: sub, Reseller: res}, nil
}

// GetRawSetting reads a raw setting value by key for internal extension controllers.
func (s *SettingService) GetRawSetting(key string) (string, error) {
	return s.getString(key)
}

// SaveRawSetting persists a raw setting value by key for internal extension controllers.
func (s *SettingService) SaveRawSetting(key, value string) error {
	return s.saveSetting(key, value)
}

// InspectCertFiles parses certificate metadata without exposing private key contents.
func InspectCertFiles(certFile, keyFile string) CertStatus {
	certFile = strings.TrimSpace(certFile)
	keyFile = strings.TrimSpace(keyFile)
	if certFile == "" || keyFile == "" {
		return CertStatus{Configured: false}
	}
	status := CertStatus{Configured: true, CertFile: certFile, KeyFile: keyFile}
	if _, err := tls.LoadX509KeyPair(certFile, keyFile); err != nil {
		status.Error = err.Error()
		return status
	}
	raw, err := os.ReadFile(certFile)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		status.Error = "invalid PEM certificate"
		return status
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.Subject = cert.Subject.CommonName
	status.Issuer = cert.Issuer.CommonName
	var names []string
	names = append(names, cert.DNSNames...)
	for _, ip := range cert.IPAddresses {
		names = append(names, ip.String())
	}
	status.DNSNames = names
	status.NotAfter = cert.NotAfter.UTC().Format(time.RFC3339)
	status.DaysLeft = int(time.Until(cert.NotAfter).Hours() / 24)
	return status
}
