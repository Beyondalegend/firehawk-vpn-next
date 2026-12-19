package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	backupAEADMagic     = "FHBK1\x00"
	backupSaltLen       = 16
	backupNonceLen      = 12
	backupKeyLen        = 32
	backupPBKDF2Iters   = 310000
	backupHeaderLen     = len(backupAEADMagic) + backupSaltLen + backupNonceLen
	maxBackupPlainBytes = 512 << 20 // 512 MiB safety cap for CLI file seal/open
)

var (
	ErrBackupFormat  = errors.New("invalid encrypted backup format")
	ErrBackupAuth    = errors.New("backup authentication failed: wrong passphrase or tampered data")
	ErrBackupPassReq = errors.New("backup passphrase must not be empty")
)

// SealBackupAEAD encrypts plaintext with AES-256-GCM using a PBKDF2-HMAC-SHA256
// derived key and binds the magic+salt+nonce header as associated data (AAD).
func SealBackupAEAD(plaintext, passphrase []byte) ([]byte, error) {
	if len(passphrase) == 0 {
		return nil, ErrBackupPassReq
	}
	salt := make([]byte, backupSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}
	nonce := make([]byte, backupNonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, string(passphrase), salt, backupPBKDF2Iters, backupKeyLen)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	header := make([]byte, 0, backupHeaderLen)
	header = append(header, backupAEADMagic...)
	header = append(header, salt...)
	header = append(header, nonce...)
	out := gcm.Seal(header, nonce, plaintext, header)
	return out, nil
}

// OpenBackupAEAD verifies the header AAD and GCM authentication tag before
// returning plaintext. Any tampering, truncation, trailing bytes, or wrong
// passphrase returns ErrBackupAuth or ErrBackupFormat.
func OpenBackupAEAD(sealed, passphrase []byte) ([]byte, error) {
	if len(passphrase) == 0 {
		return nil, ErrBackupPassReq
	}
	if len(sealed) < backupHeaderLen+16 {
		return nil, ErrBackupFormat
	}
	if string(sealed[:len(backupAEADMagic)]) != backupAEADMagic {
		return nil, ErrBackupFormat
	}
	header := sealed[:backupHeaderLen]
	salt := header[len(backupAEADMagic) : len(backupAEADMagic)+backupSaltLen]
	nonce := header[len(backupAEADMagic)+backupSaltLen:]
	ct := sealed[backupHeaderLen:]

	key, err := pbkdf2.Key(sha256.New, string(passphrase), salt, backupPBKDF2Iters, backupKeyLen)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, nonce, ct, header)
	if err != nil {
		return nil, ErrBackupAuth
	}
	return pt, nil
}

func writeFileAtomic0600(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".fhbk-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	ok = true
	return nil
}

// SealBackupFile reads src, seals it with AEAD, and atomically writes dst with mode 0600.
func SealBackupFile(src, dst string, passphrase []byte) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.Size() > maxBackupPlainBytes {
		return fmt.Errorf("backup file exceeds %d bytes", maxBackupPlainBytes)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	sealed, err := SealBackupAEAD(data, passphrase)
	if err != nil {
		return err
	}
	return writeFileAtomic0600(dst, sealed)
}

// OpenBackupFile reads src, authenticates/decrypts it, and atomically writes dst with mode 0600.
func OpenBackupFile(src, dst string, passphrase []byte) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	maxSealed := int64(maxBackupPlainBytes + backupHeaderLen + 16)
	if info.Size() > maxSealed {
		return fmt.Errorf("encrypted backup exceeds %d bytes", maxSealed)
	}
	sealed, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	pt, err := OpenBackupAEAD(sealed, passphrase)
	if err != nil {
		return err
	}
	return writeFileAtomic0600(dst, pt)
}
