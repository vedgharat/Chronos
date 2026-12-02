package storage

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestVaultPreservesGzipAndPublishesOneConcurrentObject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vault")
	vault, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	if _, err := gz.Write([]byte(`{"Records":[]}`)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			obj, err := vault.Put(t.Context(), bytes.NewReader(raw.Bytes()), int64(raw.Len()))
			if err != nil {
				t.Error(err)
				return
			}
			if obj.Encoding != "gzip" || obj.Size != int64(raw.Len()) {
				t.Errorf("wrong blob metadata: %+v", obj)
			}
			file, err := vault.Open(obj.Hash)
			if err != nil {
				t.Error(err)
				return
			}
			got, err := io.ReadAll(file)
			_ = file.Close()
			if err != nil || !bytes.Equal(got, raw.Bytes()) {
				t.Errorf("blob bytes changed: %v", err)
			}
		})
	}
	wg.Wait()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("failed to clean up or deduplicate staging: %v %v", entries, err)
	}
	if err := vault.Verify(t.Context(), entries[0].Name()); err != nil {
		t.Fatal(err)
	}
}

func TestVaultLimitAndIntegrity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vault")
	vault, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	if _, err := vault.Put(t.Context(), strings.NewReader("abcd"), 3); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected size error, got %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial object remained after failure: %v %v", entries, err)
	}
	obj, err := vault.Put(t.Context(), strings.NewReader("abc"), 3)
	if err != nil || obj.Hash != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" || obj.Encoding != "identity" {
		t.Fatalf("wrong digest or encoding: %+v, %v", obj, err)
	}
	path := filepath.Join(dir, obj.Hash)
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("abd"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := vault.Verify(t.Context(), obj.Hash); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("corrupt object returned %v", err)
	}
	if _, err := vault.Put(t.Context(), strings.NewReader("abc"), 3); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("deduplication accepted corrupted object with error %v", err)
	}
}

func TestVaultRejectsInvalidNamesAndSymlinkObjects(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vault")
	vault, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	for _, name := range []string{"", "invalid-hash", strings.Repeat("A", 64)} {
		if file, err := vault.Open(name); err == nil {
			_ = file.Close()
			t.Errorf("accepted invalid name %q", name)
		}
	}
	hash := strings.Repeat("0", 64)
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "data"), []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "data"), filepath.Join(dir, hash)); err != nil {
		t.Fatal(err)
	}
	if file, err := vault.Open(hash); err == nil {
		_ = file.Close()
		t.Error("opened a symlink as evidence")
	}
}

func BenchmarkVaultVerify4MiB(b *testing.B) {
	vault, err := Open(filepath.Join(b.TempDir(), "vault"))
	if err != nil {
		b.Fatal(err)
	}
	defer vault.Close()
	data := make([]byte, 4<<20)
	blob, err := vault.Put(b.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		if err := vault.Verify(b.Context(), blob.Hash); err != nil {
			b.Fatal(err)
		}
	}
}
