// Package storage preserves exact evidence bytes in a process-owned local vault.
package storage

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"syscall"
)

var (
	ErrTooLarge  = errors.New("evidence exceeds the byte limit")
	ErrIntegrity = errors.New("evidence SHA-256 mismatch")
)

// Blob identifies the exact bytes in storage. For gzip files Hash refers to
// the compressed stream, including its header and checksum.
type Blob struct {
	Hash     string
	Size     int64
	Encoding string
}

type Vault struct {
	root *os.Root
}

func Open(path string) (*Vault, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, fmt.Errorf("initialize evidence vault: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("evidence vault must be a private directory")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = root.Close()
		return nil, errors.New("evidence vault changed while opening")
	}
	return &Vault{root: root}, nil
}

func (v *Vault) Close() error {
	return v.root.Close()
}

func (v *Vault) Put(ctx context.Context, src io.Reader, maxBytes int64) (Blob, error) {
	if maxBytes <= 0 || maxBytes == math.MaxInt64 {
		return Blob{}, errors.New("invalid evidence byte limit")
	}
	if err := ctx.Err(); err != nil {
		return Blob{}, err
	}
	stage := ".incoming-" + rand.Text()
	file, err := v.root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Blob{}, fmt.Errorf("stage evidence: %w", err)
	}
	defer v.root.Remove(stage)
	defer file.Close()

	bounded := io.LimitReader(contextReader{ctx: ctx, source: src}, maxBytes+1)
	reader := bufio.NewReader(bounded)
	encoding := "identity"
	if header, _ := reader.Peek(2); len(header) == 2 && header[0] == 0x1f && header[1] == 0x8b {
		encoding = "gzip"
	}
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, digest), reader)
	if err != nil {
		return Blob{}, fmt.Errorf("stage evidence: %w", err)
	}
	if size > maxBytes {
		return Blob{}, ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return Blob{}, err
	}
	hash := hex.EncodeToString(digest.Sum(nil))
	if err := file.Chmod(0o400); err != nil {
		return Blob{}, fmt.Errorf("protect evidence: %w", err)
	}
	if err := file.Sync(); err != nil {
		return Blob{}, fmt.Errorf("sync evidence: %w", err)
	}

	// A same-directory hard link makes publication atomic without replacing a
	// concurrently published object. Each upload can retain separate provenance.
	if err := v.root.Link(stage, hash); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return Blob{}, fmt.Errorf("publish evidence: %w", err)
		}
		if err := v.Verify(ctx, hash); err != nil {
			return Blob{}, fmt.Errorf("verify existing evidence: %w", err)
		}
	}
	if err := v.syncDirectory(); err != nil {
		return Blob{}, fmt.Errorf("sync evidence directory: %w", err)
	}
	return Blob{Hash: hash, Size: size, Encoding: encoding}, nil
}

func (v *Vault) Open(hash string) (*os.File, error) {
	if len(hash) != sha256.Size*2 || strings.Trim(hash, "0123456789abcdef") != "" {
		return nil, errors.New("invalid evidence SHA-256")
	}
	before, err := v.root.Lstat(hash)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("evidence object must be a regular file")
	}
	file, err := v.root.Open(hash)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = file.Close()
		return nil, errors.New("evidence object changed while opening")
	}
	return file, nil
}

func (v *Vault) Verify(ctx context.Context, hash string) error {
	file, err := v.Open(hash)
	if err != nil {
		return err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, contextReader{ctx: ctx, source: file}); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != hash {
		return ErrIntegrity
	}
	return nil
}

func (v *Vault) syncDirectory() error {
	dir, err := v.root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	err = dir.Sync()
	// Some supported filesystems provide atomic namespace updates but do not
	// expose directory fsync. File bytes were synced before publication.
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
		return nil
	}
	return err
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r contextReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(buf)
}
