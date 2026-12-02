package integrity

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

// VerifyPath accepts a file containing a USTAR bundle or an unpacked directory.
func VerifyPath(ctx context.Context, filename string, key ed25519.PublicKey) (Result, error) {
	if filename == "" {
		return Result{}, fmt.Errorf("%w: expected a bundle path", ErrSchema)
	}
	filename = filepath.Clean(filename)
	info, err := os.Lstat(filename)
	if err != nil {
		return Result{}, err
	}
	switch {
	case info.IsDir():
		return VerifyDirectory(ctx, filename, key)
	case !info.Mode().IsRegular():
		return Result{}, fmt.Errorf("%w: expected a regular file or directory", ErrSchema)
	}
	file, err := os.OpenFile(filename, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return Result{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return Result{}, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return Result{}, fmt.Errorf("%w: archive changed before verification", ErrContent)
	}
	return VerifyTar(ctx, file, key)
}

// VerifyDirectory verifies an unpacked bundle without following links. It
// permits only the signed files, the manifest, and the directories they need.
func VerifyDirectory(ctx context.Context, directory string, key ed25519.PublicKey) (Result, error) {
	if directory == "" {
		return Result{}, fmt.Errorf("%w: expected a bundle directory", ErrSchema)
	}
	directory = filepath.Clean(directory)
	info, err := os.Lstat(directory)
	if err != nil {
		return Result{}, err
	}
	if !info.IsDir() {
		return Result{}, fmt.Errorf("%w: expected a bundle directory", ErrSchema)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Result{}, err
	}
	defer root.Close()
	rootFile, err := root.Open(".")
	if err != nil {
		return Result{}, err
	}
	defer rootFile.Close()
	rootInfo, err := rootFile.Stat()
	if err != nil {
		return Result{}, err
	}
	if !os.SameFile(info, rootInfo) {
		return Result{}, fmt.Errorf("%w: bundle root changed during verification", ErrContent)
	}

	raw, err := readDirectoryManifest(ctx, rootFile)
	if err != nil {
		return Result{}, err
	}
	manifest, err := decodeManifest(raw, key)
	if err != nil {
		return Result{}, err
	}
	result := manifestResult(manifest)
	pending := make(map[string]Entry, len(manifest.Entries)+1)
	directories := make(map[string]struct{})
	for _, entry := range manifest.Entries {
		pending[entry.Path] = entry
		for parent := path.Dir(entry.Path); parent != "."; parent = path.Dir(parent) {
			directories[parent] = struct{}{}
		}
	}
	digest := sha256.Sum256(raw)
	pending[manifestName] = Entry{Path: manifestName, Size: int64(len(raw)), SHA256: hex.EncodeToString(digest[:])}
	if err := verifyDirectoryEntries(ctx, rootFile, "", pending, directories, &result); err != nil {
		return result, err
	}
	if len(pending) > 0 {
		return result, fmt.Errorf("%w: directory is missing %d expected files", ErrContent, len(pending))
	}
	result.Valid = true
	return result, nil
}

func readDirectoryManifest(ctx context.Context, root *os.File) ([]byte, error) {
	file, err := openRelative(root, manifestName, false)
	if err != nil {
		return nil, fmt.Errorf("%w: opening manifest: %w", ErrContent, err)
	}
	defer file.Close()
	reader := contextReader{ctx, file}
	raw, err := io.ReadAll(io.LimitReader(reader, maxManifest+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxManifest {
		return nil, ErrLimits
	}
	return raw, nil
}

func verifyDirectoryEntries(ctx context.Context, directory *os.File, prefix string, pending map[string]Entry, directories map[string]struct{}, result *Result) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, readErr := directory.Readdirnames(64)
		for _, name := range names {
			current := prefix + name
			if _, exists := directories[current]; exists {
				delete(directories, current)
				child, err := openRelative(directory, name, true)
				if err != nil {
					return fmt.Errorf("%w: opening directory %q: %w", ErrContent, current, err)
				}
				err = verifyDirectoryEntries(ctx, child, current+"/", pending, directories, result)
				if err = errors.Join(err, child.Close()); err != nil {
					return err
				}
				continue
			}
			entry, exists := pending[current]
			if !exists {
				return fmt.Errorf("%w: unsigned directory entry %q", ErrSchema, current)
			}
			file, err := openRelative(directory, name, false)
			if err != nil {
				return fmt.Errorf("%w: opening entry %q: %w", ErrContent, current, err)
			}
			err = validateContent(ctx, io.Discard, file, entry)
			if err = errors.Join(err, file.Close()); err != nil {
				return err
			}
			delete(pending, current)
			if current != manifestName {
				result.VerifiedEntries++
				result.VerifiedBytes += entry.Size
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

// Open one component relative to a held directory descriptor so that no
// mutable ancestor is reopened while verifying an entry.
func openRelative(parent *os.File, name string, directory bool) (*os.File, error) {
	if !validBundlePath(name) || strings.Contains(name, "/") {
		return nil, ErrSchema
	}
	defer runtime.KeepAlive(parent)
	parentFD := int(parent.Fd())
	var before unix.Stat_t
	if err := unix.Fstatat(parentFD, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	fileType := uint32(unix.S_IFREG)
	if directory {
		flags |= unix.O_DIRECTORY
		fileType = unix.S_IFDIR
	}
	if uint32(before.Mode)&unix.S_IFMT != fileType || (!directory && before.Nlink != 1) {
		return nil, fmt.Errorf("%w: unsupported directory entry type", ErrSchema)
	}
	fd, err := unix.Openat(parentFD, name, flags, 0)
	if err != nil {
		return nil, err
	}
	var after unix.Stat_t
	if err := unix.Fstat(fd, &after); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	if before.Dev != after.Dev || before.Ino != after.Ino ||
		uint32(after.Mode)&unix.S_IFMT != fileType || (!directory && after.Nlink != 1) {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("%w: directory entry changed during verification", ErrContent)
	}
	return os.NewFile(uintptr(fd), name), nil
}
