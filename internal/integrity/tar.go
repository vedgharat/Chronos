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
	"slices"
	"strings"
)

const tarBlockSize = 512

// WriteTar writes a canonical file-only USTAR archive. Publish the output only
// after this function succeeds, since a source may fail validation mid-stream.
func WriteTar(ctx context.Context, dst io.Writer, metadata Metadata, inputs []Input, key ed25519.PrivateKey) (Manifest, error) {
	if err := ctx.Err(); err != nil {
		return Manifest{}, err
	}
	if len(inputs) > maxEntries {
		return Manifest{}, ErrLimits
	}
	sorted := slices.Clone(inputs)
	slices.SortFunc(sorted, func(a, b Input) int {
		return strings.Compare(a.Path, b.Path)
	})
	entries := make([]Entry, len(sorted))
	for i, input := range sorted {
		if input.Open == nil {
			return Manifest{}, fmt.Errorf("%w: missing entry source", ErrSchema)
		}
		entries[i] = entryFromInput(input)
	}
	manifest, raw, err := encodeManifest(SignedManifest{
		SchemaVersion: schemaVersion, Metadata: manifestMetadata(metadata),
		Entries: entries, SignatureAlgorithm: algorithm,
	}, key)
	if err != nil {
		return Manifest{}, err
	}

	writer := tar.NewWriter(dst)
	if err := writeTarHeader(writer, manifestName, int64(len(raw))); err != nil {
		return Manifest{}, err
	}
	if _, err := writer.Write(raw); err != nil {
		return Manifest{}, err
	}
	for i, input := range sorted {
		if err := ctx.Err(); err != nil {
			return Manifest{}, err
		}
		if err := writeTarHeader(writer, input.Path, input.Size); err != nil {
			return Manifest{}, err
		}
		file, err := input.Open()
		if err != nil {
			return Manifest{}, fmt.Errorf("open %q: %w", input.Path, err)
		}
		validationErr := validateContent(ctx, writer, file, entries[i])
		if err := errors.Join(validationErr, file.Close()); err != nil {
			return Manifest{}, err
		}
	}
	if err := writer.Close(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func writeTarHeader(w *tar.Writer, path string, size int64) error {
	return w.WriteHeader(&tar.Header{
		Name: path, Size: size, Mode: 0600, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR,
	})
}

// VerifyTar verifies a bundle without extracting any archive content.
func VerifyTar(ctx context.Context, src io.Reader, key ed25519.PublicKey) (Result, error) {
	src = contextReader{ctx, src}
	manifestHeader, err := readTarHeader(src)
	if err != nil {
		return Result{}, err
	}
	if manifestHeader.Name != manifestName {
		return Result{}, fmt.Errorf("%w: manifest must be the first archive entry", ErrSchema)
	}
	if manifestHeader.Size > maxManifest {
		return Result{}, ErrLimits
	}
	raw := make([]byte, manifestHeader.Size)
	if _, err := io.ReadFull(src, raw); err != nil {
		return Result{}, fmt.Errorf("%w: reading manifest: %w", ErrContent, err)
	}
	if err := readZeroBytes(src, tarPadding(manifestHeader.Size)); err != nil {
		return Result{}, err
	}
	manifest, err := decodeManifest(raw, key)
	if err != nil {
		return Result{}, err
	}
	result := manifestResult(manifest)
	for _, entry := range manifest.Entries {
		header, err := readTarHeader(src)
		if err != nil {
			return result, err
		}
		if header.Name != entry.Path || header.Size != entry.Size {
			return result, fmt.Errorf("%w: expected signed entry %q", ErrContent, entry.Path)
		}
		contents := io.LimitReader(src, header.Size)
		if err := validateContent(ctx, io.Discard, contents, entry); err != nil {
			return result, err
		}
		if err := readZeroBytes(src, tarPadding(header.Size)); err != nil {
			return result, err
		}
		result.VerifiedEntries++
		result.VerifiedBytes += entry.Size
	}
	if err := readZeroBytes(src, 2*tarBlockSize); err != nil {
		return result, err
	}
	if err := requireEOF(src); err != nil {
		return result, fmt.Errorf("%w: after end of archive: %w", ErrContent, err)
	}
	result.Valid = true
	return result, nil
}

func readTarHeader(src io.Reader) (*tar.Header, error) {
	var block [tarBlockSize]byte
	if _, err := io.ReadFull(src, block[:]); err != nil {
		return nil, fmt.Errorf("%w: reading archive header: %w", ErrContent, err)
	}
	// Only regular USTAR entries are part of the format. Check the physical
	// type byte before archive/tar can interpret extension or sparse records.
	if block[156] != tar.TypeReg {
		return nil, fmt.Errorf("%w: expected a regular USTAR entry", ErrSchema)
	}
	header, err := tar.NewReader(bytes.NewReader(block[:])).Next()
	if err != nil || header.Format != tar.FormatUSTAR || header.Size < 0 ||
		header.Linkname != "" || header.Typeflag != tar.TypeReg || !validBundlePath(header.Name) {
		return nil, fmt.Errorf("%w: malformed or unsupported USTAR header", ErrSchema)
	}
	return header, nil
}

func readZeroBytes(src io.Reader, count int64) error {
	var block, zero [2 * tarBlockSize]byte
	if _, err := io.ReadFull(src, block[:count]); err != nil {
		return fmt.Errorf("%w: reading archive padding: %w", ErrContent, err)
	}
	if block != zero {
		return fmt.Errorf("%w: archive has nonzero padding or extra entries", ErrContent)
	}
	return nil
}

func tarPadding(size int64) int64 {
	return (tarBlockSize - size%tarBlockSize) % tarBlockSize
}

func validateContent(ctx context.Context, dst io.Writer, src io.Reader, entry Entry) error {
	reader := contextReader{ctx, src}
	digest := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(dst, digest), reader, entry.Size); err != nil {
		return fmt.Errorf("%w: reading %q: %w", ErrContent, entry.Path, err)
	}
	if err := requireEOF(reader); err != nil {
		return fmt.Errorf("%w: size mismatch for %q: %w", ErrContent, entry.Path, err)
	}
	if hex.EncodeToString(digest.Sum(nil)) != entry.SHA256 {
		return fmt.Errorf("%w: SHA-256 mismatch for %q", ErrContent, entry.Path)
	}
	return nil
}

func requireEOF(reader io.Reader) error {
	var extra [1]byte
	_, err := io.ReadFull(reader, extra[:])
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("unexpected bytes")
	}
	return err
}

type contextReader struct {
	ctx context.Context
	src io.Reader
}

func (reader contextReader) Read(data []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.src.Read(data)
}
