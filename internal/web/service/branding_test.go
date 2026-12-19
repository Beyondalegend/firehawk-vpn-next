package service

import (
	"testing"
)

func TestValidateBrandLogo(t *testing.T) {
	if _, err := ValidateBrandLogo(""); err != nil {
		t.Fatalf("empty logo should be valid: %v", err)
	}
	if _, err := ValidateBrandLogo("data:image/png;base64,iVBORw0KGgo="); err != nil {
		t.Fatalf("png data URI should be valid: %v", err)
	}
	if _, err := ValidateBrandLogo("https://example.com/logo.png"); err != nil {
		t.Fatalf("https URL should be valid: %v", err)
	}
	if _, err := ValidateBrandLogo("data:image/svg+xml;base64,PHN2Zz4="); err == nil {
		t.Fatal("SVG data URI must be rejected to prevent XSS")
	}
	if _, err := ValidateBrandLogo("javascript:alert(1)"); err == nil {
		t.Fatal("javascript URI must be rejected")
	}
}

func TestValidateBrandColor(t *testing.T) {
	got, err := ValidateBrandColor("#FF6B00")
	if err != nil || got != "#ff6b00" {
		t.Fatalf("got %q, %v", got, err)
	}
	got, err = ValidateBrandColor("")
	if err != nil || got != "#ff6b00" {
		t.Fatalf("empty default got %q, %v", got, err)
	}
	if _, err := ValidateBrandColor("red;background:url(x)"); err == nil {
		t.Fatal("invalid color must be rejected")
	}
}

func TestValidateDomainName(t *testing.T) {
	got, err := ValidateDomainName("https://Panel.Example.com:8443/path")
	if err != nil || got != "panel.example.com" {
		t.Fatalf("got %q, %v", got, err)
	}
	got, err = ValidateDomainName("185.19.33.48")
	if err != nil || got != "185.19.33.48" {
		t.Fatalf("IP got %q, %v", got, err)
	}
	if _, err := ValidateDomainName("bad domain name"); err == nil {
		t.Fatal("invalid domain must be rejected")
	}
}
