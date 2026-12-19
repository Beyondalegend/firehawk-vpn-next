package web

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeSelfSignedCert(t *testing.T, dir string) (string, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func testLoopbackListener(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func TestWrapWebListenerTLS(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := writeSelfSignedCert(t, dir)
	badCert := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(badCert, []byte("not a cert"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Intentional HTTP-only (both empty).
	ln := testLoopbackListener(t)
	got, useTLS, err := wrapWebListenerTLS(ln, "", "", nil)
	if err != nil || useTLS || got == nil {
		t.Fatalf("HTTP-only failed: got=%v useTLS=%v err=%v", got, useTLS, err)
	}
	_ = got.Close()

	// 2. Partial TLS config fails closed.
	ln = testLoopbackListener(t)
	if _, _, err := wrapWebListenerTLS(ln, certPath, "", nil); err == nil {
		t.Fatal("expected error for partial TLS config (cert only)")
	}

	// 3. Invalid cert fails closed (never falls back to HTTP).
	ln = testLoopbackListener(t)
	if _, _, err := wrapWebListenerTLS(ln, badCert, keyPath, nil); err == nil {
		t.Fatal("expected error for invalid certificate")
	}

	// 4. Missing cert fails closed.
	ln = testLoopbackListener(t)
	if _, _, err := wrapWebListenerTLS(ln, filepath.Join(dir, "missing.pem"), keyPath, nil); err == nil {
		t.Fatal("expected error for missing certificate")
	}

	// 5. Valid cert wraps with TLS 1.2+.
	ln = testLoopbackListener(t)
	tlsLn, useTLS, err := wrapWebListenerTLS(ln, certPath, keyPath, nil)
	if err != nil || !useTLS {
		t.Fatalf("valid TLS failed: useTLS=%v err=%v", useTLS, err)
	}
	defer func() { _ = tlsLn.Close() }()

	go func() {
		conn, acceptErr := tlsLn.Accept()
		if acceptErr == nil {
			if tc, ok := conn.(*tls.Conn); ok {
				_ = tc.Handshake()
			}
			_ = conn.Close()
		}
	}()
	client, err := tls.Dial("tcp", tlsLn.Addr().String(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("TLS handshake failed: %v", err)
	}
	if state := client.ConnectionState(); state.Version < tls.VersionTLS12 {
		t.Fatalf("negotiated TLS version below 1.2: %x", state.Version)
	}
	_ = client.Close()
}
