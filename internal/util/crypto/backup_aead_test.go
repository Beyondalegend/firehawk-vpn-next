package crypto

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestBackupAEADRoundTripAndTamperRejection(t *testing.T) {
	plain := []byte("firehawk-sensitive-sqlite-backup-payload")
	pass := []byte("correct-horse-battery-staple")

	sealed, err := SealBackupAEAD(plain, pass)
	if err != nil {
		t.Fatalf("SealBackupAEAD: %v", err)
	}
	if bytes.Contains(sealed, plain) {
		t.Fatal("plaintext leaked into sealed output")
	}

	got, err := OpenBackupAEAD(sealed, pass)
	if err != nil {
		t.Fatalf("OpenBackupAEAD: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("decrypted mismatch: got %q want %q", got, plain)
	}

	// Wrong passphrase must fail authentication.
	if _, err := OpenBackupAEAD(sealed, []byte("wrong-pass")); !errors.Is(err, ErrBackupAuth) {
		t.Fatalf("expected ErrBackupAuth on wrong passphrase, got %v", err)
	}

	// Flipping a ciphertext byte must fail authentication.
	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-5] ^= 0x01
	if _, err := OpenBackupAEAD(tampered, pass); !errors.Is(err, ErrBackupAuth) {
		t.Fatalf("expected ErrBackupAuth on tampered ciphertext, got %v", err)
	}

	// Flipping a header byte (AAD) must fail authentication.
	hdrTampered := append([]byte(nil), sealed...)
	hdrTampered[len(backupAEADMagic)] ^= 0x80
	if _, err := OpenBackupAEAD(hdrTampered, pass); !errors.Is(err, ErrBackupAuth) {
		t.Fatalf("expected ErrBackupAuth on tampered header, got %v", err)
	}

	// Truncated or bad magic must fail format check.
	if _, err := OpenBackupAEAD(sealed[:10], pass); !errors.Is(err, ErrBackupFormat) {
		t.Fatalf("expected ErrBackupFormat on truncated data, got %v", err)
	}
	if _, err := OpenBackupAEAD(append([]byte("BADMAGIC"), sealed...), pass); !errors.Is(err, ErrBackupFormat) {
		t.Fatalf("expected ErrBackupFormat on bad magic, got %v", err)
	}

	// Trailing byte must fail authentication.
	if _, err := OpenBackupAEAD(append(append([]byte(nil), sealed...), 0x00), pass); !errors.Is(err, ErrBackupAuth) {
		t.Fatalf("expected ErrBackupAuth on trailing byte, got %v", err)
	}

	// File helper round-trip verifies mode 0600 on Linux.
	dir := t.TempDir()
	src := filepath.Join(dir, "in.tar.gz")
	enc := filepath.Join(dir, "out.fhaead")
	dec := filepath.Join(dir, "dec.tar.gz")
	if err := os.WriteFile(src, plain, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SealBackupFile(src, enc, pass); err != nil {
		t.Fatalf("SealBackupFile: %v", err)
	}
	if err := OpenBackupFile(enc, dec, pass); err != nil {
		t.Fatalf("OpenBackupFile: %v", err)
	}
	decBytes, err := os.ReadFile(dec)
	if err != nil || !bytes.Equal(decBytes, plain) {
		t.Fatalf("file round-trip mismatch: err=%v", err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(enc)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("expected enc mode 0600, got %v (err=%v)", fi.Mode().Perm(), err)
		}
	}

	// Empty passphrase must be rejected by both Seal and Open.
	if _, err := SealBackupAEAD(plain, nil); !errors.Is(err, ErrBackupPassReq) {
		t.Fatalf("expected ErrBackupPassReq on empty seal passphrase, got %v", err)
	}
	if _, err := OpenBackupAEAD(sealed, nil); !errors.Is(err, ErrBackupPassReq) {
		t.Fatalf("expected ErrBackupPassReq on empty open passphrase, got %v", err)
	}

	// Empty plaintext must round-trip cleanly.
	emptySealed, err := SealBackupAEAD([]byte{}, pass)
	if err != nil {
		t.Fatalf("seal empty plaintext: %v", err)
	}
	emptyGot, err := OpenBackupAEAD(emptySealed, pass)
	if err != nil || len(emptyGot) != 0 {
		t.Fatalf("open empty plaintext: len=%d err=%v", len(emptyGot), err)
	}

	// Consecutive seals must use unique random salt+nonce headers.
	sealed2, err := SealBackupAEAD(plain, pass)
	if err != nil {
		t.Fatalf("second SealBackupAEAD: %v", err)
	}
	if bytes.Equal(sealed[:backupHeaderLen], sealed2[:backupHeaderLen]) {
		t.Fatal("salt+nonce header was reused across consecutive seals")
	}

	// Failed OpenBackupFile must not create destination file.
	badDst := filepath.Join(dir, "should-not-exist.tar.gz")
	if err := OpenBackupFile(enc, badDst, []byte("wrong-pass")); !errors.Is(err, ErrBackupAuth) {
		t.Fatalf("expected ErrBackupAuth from OpenBackupFile, got %v", err)
	}
	if _, err := os.Stat(badDst); !os.IsNotExist(err) {
		t.Fatalf("expected no destination file after failed OpenBackupFile, err=%v", err)
	}

	// Atomic overwrite must enforce mode 0600 even if dst previously existed as 0644.
	if runtime.GOOS != "windows" {
		preExisting := filepath.Join(dir, "preexisting.fhaead")
		if err := os.WriteFile(preExisting, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := SealBackupFile(src, preExisting, pass); err != nil {
			t.Fatalf("overwrite SealBackupFile: %v", err)
		}
		fi, err := os.Stat(preExisting)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("expected overwritten mode 0600, got %v (err=%v)", fi.Mode().Perm(), err)
		}
	}
}
