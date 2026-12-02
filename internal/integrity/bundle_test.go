package integrity

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"chronos/internal/domain"
)

var vectorTime = time.Date(2026, time.January, 15, 10, 0, 0, 0, time.UTC)

func testMetadata() Metadata {
	return Metadata{
		InvestigationID:    "case-1",
		ExportedAt:         vectorTime,
		ToolVersion:        "0.1.0",
		Selection:          domain.Selection{At: vectorTime},
		ProjectionRevision: 2,
	}
}

func vectorKey() ed25519.PrivateKey {
	var seed [ed25519.SeedSize]byte
	for i := range seed {
		seed[i] = byte(i)
	}
	return ed25519.NewKeyFromSeed(seed[:])
}

func testInputs() []Input {
	artifact := []byte("original AWS evidence\n")
	digest := sha256.Sum256(artifact)
	return []Input{
		Bytes("report.md", []byte("# Investigation\n")),
		{
			ArtifactID: "artifact-1",
			Path:       "artifacts/artifact-1.json",
			Kind:       KindArtifact,
			Source:     "aws-config",
			Size:       int64(len(artifact)),
			SHA256:     hex.EncodeToString(digest[:]),
			Open: func() (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(artifact)), nil
			},
		},
		Bytes("report.json", []byte("{\"status\":\"unknown\"}\n")),
	}
}

func writeTestArchive(t testing.TB) []byte {
	t.Helper()
	var buffer bytes.Buffer
	_, err := WriteTar(context.Background(), &buffer, testMetadata(), testInputs(), vectorKey())
	if err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestVerifyAuthenticatesEveryExportedFile(t *testing.T) {
	key := vectorKey().Public().(ed25519.PublicKey)
	archive := writeTestArchive(t)
	result, err := VerifyTar(t.Context(), bytes.NewReader(archive), key)
	if err != nil || !result.Valid || result.VerifiedEntries != 3 || result.InvestigationID != "case-1" {
		t.Fatalf("verification result = %+v, %v", result, err)
	}

	altered := bytes.Replace(archive, []byte("original AWS evidence"), []byte("modified AWS evidence"), 1)
	if _, err := VerifyTar(t.Context(), bytes.NewReader(altered), key); !errors.Is(err, ErrContent) {
		t.Fatalf("modified artifact: %v", err)
	}
	altered = bytes.Replace(archive, []byte("# Investigation"), []byte("# Modified case"), 1)
	if _, err := VerifyTar(t.Context(), bytes.NewReader(altered), key); !errors.Is(err, ErrContent) {
		t.Fatalf("modified report: %v", err)
	}
	altered = bytes.Replace(archive, []byte("case-1"), []byte("case-9"), 1)
	if _, err := VerifyTar(t.Context(), bytes.NewReader(altered), key); !errors.Is(err, ErrSignature) {
		t.Fatalf("modified investigation ID: %v", err)
	}

	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{99}, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	if _, err := VerifyTar(t.Context(), bytes.NewReader(archive), other); !errors.Is(err, ErrTrust) {
		t.Fatalf("untrusted signing key: %v", err)
	}
	tests := map[string][]byte{
		"truncated":      archive[:len(archive)-512],
		"trailing bytes": append(bytes.Clone(archive), '\n'),
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := VerifyTar(t.Context(), bytes.NewReader(input), key); err == nil {
				t.Fatal("invalid archive verified")
			}
		})
	}
}

func TestSignedManifestGoldenVector(t *testing.T) {
	key := vectorKey()
	var first, second bytes.Buffer
	inputs := testInputs()
	manifest, err := WriteTar(t.Context(), &first, testMetadata(), inputs, key)
	if err != nil {
		t.Fatal(err)
	}
	inputs[0], inputs[2] = inputs[2], inputs[0]
	if _, err := WriteTar(t.Context(), &second, testMetadata(), inputs, key); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("input order changed canonical archive")
	}
	if manifest.MerkleRoot != "057ec9417a4cc19cb8507bcad7e3ad22b43bef087491c5af0bdeaa59f7a0f19c" {
		t.Errorf("Merkle root = %s", manifest.MerkleRoot)
	}
	if actual := hex.EncodeToString(manifest.Signature); actual != "27d26286970aec82a1fc46d8e532cb09a2a8134cb5e2b51e750beb2bc61ac792226168de8069407b262431f341d336957cf96b826e8deb0510e5df1c51e88800" {
		t.Errorf("signature = %s", actual)
	}
}

func writeTestDirectory(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	reader := tar.NewReader(bytes.NewReader(writeTestArchive(t)))
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return root
		}
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(root, header.Name)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDirectoryChecksMissingUnsignedAndSymlinkEntries(t *testing.T) {
	key := vectorKey().Public().(ed25519.PublicKey)
	root := writeTestDirectory(t)
	if result, err := VerifyDirectory(t.Context(), root, key); err != nil || !result.Valid {
		t.Fatalf("directory verification = %+v, %v", result, err)
	}

	path := filepath.Join(root, "report.md")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyDirectory(t.Context(), root, key); !errors.Is(err, ErrContent) {
		t.Fatalf("missing report: %v", err)
	}
	if err := os.Symlink("report.json", path); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyDirectory(t.Context(), root, key); err == nil {
		t.Fatal("symlink verified")
	}

	root = writeTestDirectory(t)
	if err := os.WriteFile(filepath.Join(root, "unsigned.txt"), []byte("external note"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyDirectory(t.Context(), root, key); err == nil {
		t.Fatal("unsigned entry verified")
	}
}

func TestWriterRejectsChangedSourceAndAmbiguousPaths(t *testing.T) {
	key := vectorKey()
	inputs := testInputs()
	inputs[1].Open = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewBufferString("modified AWS evidence\n")), nil
	}
	if _, err := WriteTar(t.Context(), io.Discard, testMetadata(), inputs, key); !errors.Is(err, ErrContent) {
		t.Fatalf("changed vault artifact: %v", err)
	}
	for _, path := range []string{"report.md", "report.md/notes", "Report.MD", "../report.md", "manifest.json", "/report.md", "con", "empty//child"} {
		t.Run(path, func(t *testing.T) {
			inputs := append(testInputs(), Bytes(path, nil))
			if _, err := WriteTar(t.Context(), io.Discard, testMetadata(), inputs, key); !errors.Is(err, ErrSchema) {
				t.Fatalf("ambiguous path %q: %v", path, err)
			}
		})
	}
}

func TestGeneratedKeyPairRoundTripsAndDoesNotReplaceKeys(t *testing.T) {
	dir := t.TempDir()
	privatePath, publicPath := filepath.Join(dir, "private.pem"), filepath.Join(dir, "public.pem")
	if err := GenerateKeyPair(privatePath, publicPath); err != nil {
		t.Fatal(err)
	}
	private, err := LoadPrivateKey(privatePath)
	if err != nil {
		t.Fatal(err)
	}
	public, err := LoadPublicKey(publicPath)
	if err != nil || !private.Public().(ed25519.PublicKey).Equal(public) {
		t.Fatalf("key mismatch: %v", err)
	}
	if err := GenerateKeyPair(privatePath, publicPath); !errors.Is(err, os.ErrExist) {
		t.Fatalf("recreating key: %v", err)
	}
	info, err := os.Stat(privatePath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private key info = %+v, %v", info, err)
	}
	if err := os.Chmod(privatePath, 0660); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPrivateKey(privatePath); err == nil {
		t.Fatal("loaded private key with group permissions")
	}
}

func FuzzVerifier(f *testing.F) {
	f.Add(writeTestArchive(f))
	f.Add([]byte("invalid manifest"))
	key := vectorKey().Public().(ed25519.PublicKey)
	f.Fuzz(func(t *testing.T, data []byte) {
		result, err := VerifyTar(t.Context(), bytes.NewReader(data), key)
		if (err == nil) != result.Valid {
			t.Fatal("verification status disagrees with error")
		}
	})
}

func BenchmarkVerifyTar(b *testing.B) {
	for _, size := range []int{1024, 1 << 20} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			var buffer bytes.Buffer
			input := []Input{Bytes("report.json", bytes.Repeat([]byte{'x'}, size))}
			key := vectorKey()
			if _, err := WriteTar(b.Context(), &buffer, testMetadata(), input, key); err != nil {
				b.Fatal(err)
			}
			pub := key.Public().(ed25519.PublicKey)
			b.SetBytes(int64(size))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, err := VerifyTar(b.Context(), bytes.NewReader(buffer.Bytes()), pub); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
