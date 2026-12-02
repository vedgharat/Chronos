package integrity

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

const maxKeyBytes = 8 << 10

// GenerateKeyPair writes independent PKCS#8 and PKIX PEM files. Existing keys
// are never overwritten.
func GenerateKeyPair(privatePath, publicPath string) error {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	publicDER, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		return err
	}
	info, err := writePEM(privatePath, "PRIVATE KEY", privateDER, 0600)
	if err != nil {
		return err
	}
	if _, err := writePEM(publicPath, "PUBLIC KEY", publicDER, 0644); err != nil {
		return errors.Join(err, removeCreatedFile(privatePath, info))
	}
	return nil
}

func LoadPrivateKey(path string) (ed25519.PrivateKey, error) {
	raw, err := readKeyPEM(path, "PRIVATE KEY", true)
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%w: expected an Ed25519 private key", ErrTrust)
	}
	return key, nil
}

func LoadPublicKey(path string) (ed25519.PublicKey, error) {
	raw, err := readKeyPEM(path, "PUBLIC KEY", false)
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKIXPublicKey(raw)
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("%w: expected an Ed25519 public key", ErrTrust)
	}
	return key, nil
}

func readKeyPEM(path, pemType string, private bool) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (private && info.Mode().Perm()&0077 != 0) {
		return nil, fmt.Errorf("%w: expected a regular key file with safe permissions", ErrTrust)
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxKeyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxKeyBytes {
		return nil, ErrLimits
	}
	raw = bytes.TrimSpace(raw)
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != pemType || len(block.Headers) != 0 ||
		len(bytes.TrimSpace(rest)) != 0 || !bytes.HasPrefix(raw, []byte("-----BEGIN "+pemType+"-----")) {
		return nil, fmt.Errorf("%w: unexpected PEM key encoding", ErrTrust)
	}
	return block.Bytes, nil
}

func writePEM(path, pemType string, raw []byte, mode os.FileMode) (os.FileInfo, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return nil, err
	}
	info, statErr := file.Stat()
	if statErr != nil {
		return nil, errors.Join(statErr, file.Close())
	}
	writeErr := pem.Encode(file, &pem.Block{Type: pemType, Bytes: raw})
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return nil, errors.Join(err, removeCreatedFile(path, info))
	}
	return info, nil
}

func removeCreatedFile(path string, created os.FileInfo) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(info, created) {
		return fmt.Errorf("key file changed before cleanup")
	}
	return os.Remove(path)
}
