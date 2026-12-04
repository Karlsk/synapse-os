package runner

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

const (
	// MaxImages is the maximum number of images allowed on a single message.
	MaxImages = 5
	// MaxImageBytes is the per-image byte cap (5 MiB, matching Claude API limits).
	MaxImageBytes = 5 * 1024 * 1024
	// ImageOnlyPrompt is sent to CLI runners when a user sends images without text.
	ImageOnlyPrompt = "See the attached image(s)."

	defaultAttachmentsDir = "./data/attachments"
)

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	pngMagic    = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	jpegMagic   = []byte{0xFF, 0xD8, 0xFF}
	gif87Magic  = []byte("GIF87a")
	gif89Magic  = []byte("GIF89a")
	riffMagic   = []byte{'R', 'I', 'F', 'F'}
	webpMagic   = []byte{'W', 'E', 'B', 'P'}
)

// StoredImage holds raw image bytes and verified MIME type read back for serving.
type StoredImage struct {
	Bytes     []byte
	MediaType string
}

// ImageAttachmentStore persists multimodal message image attachments under a
// tenant-isolated directory separate from agent workspaces.
type ImageAttachmentStore struct {
	root string
}

// NewImageAttachmentStore creates an ImageAttachmentStore rooted at dir
// (defaults to "./data/attachments" when blank).
func NewImageAttachmentStore(dir string) *ImageAttachmentStore {
	d := strings.TrimSpace(dir)
	if d == "" {
		d = defaultAttachmentsDir
	}
	abs, err := filepath.Abs(d)
	if err != nil {
		abs = filepath.Clean(d)
	} else {
		abs = filepath.Clean(abs)
	}
	return &ImageAttachmentStore{root: abs}
}

// Save atomically validates all uploads (count, base64, size, magic bytes —
// ignoring client-declared MediaType) and writes them under the tenant-isolated
// message attachment directory using temp+rename atomic commits.
func (s *ImageAttachmentStore) Save(ctx context.Context, ownerID, messageID string, uploads []model.ImageUpload) ([]model.ImageAttachment, error) {
	tenantDir, err := tenant.Path(ctx, s.root)
	if err != nil {
		return nil, err
	}
	if !validUUID(ownerID) || !validUUID(messageID) {
		return nil, apperror.InvalidArg("Invalid id")
	}
	if len(uploads) == 0 {
		return []model.ImageAttachment{}, nil
	}
	if len(uploads) > MaxImages {
		return nil, apperror.InvalidArg(fmt.Sprintf("At most %d images per message", MaxImages))
	}

	// Allow ~4% whitespace slack for standard 76-char MIME line-wrapped base64;
	// exact decoded byte size is still enforced immediately after decoding.
	encodedMax := base64.StdEncoding.EncodedLen(MaxImageBytes)
	maxEncodedLen := encodedMax + encodedMax/24 + 8
	decoded := make([][]byte, 0, len(uploads))
	types := make([]string, 0, len(uploads))
	for _, u := range uploads {
		// Reject oversized base64 strings before allocating the decoded buffer.
		if len(u.Data) > maxEncodedLen {
			return nil, apperror.InvalidArg(fmt.Sprintf("Image exceeds %d MB", MaxImageBytes/1024/1024))
		}
		raw, err := base64.StdEncoding.DecodeString(u.Data)
		if err != nil {
			return nil, apperror.InvalidArg("Image is not valid base64")
		}
		if len(raw) > MaxImageBytes {
			return nil, apperror.InvalidArg(fmt.Sprintf("Image exceeds %d MB", MaxImageBytes/1024/1024))
		}
		mt, ok := SniffImage(raw)
		if !ok {
			return nil, apperror.InvalidArg("Only PNG, JPEG, GIF and WebP images are supported")
		}
		decoded = append(decoded, raw)
		types = append(types, mt)
	}

	dir, err := tenant.SafeJoin(tenantDir, ownerID, messageID)
	if err != nil {
		return nil, apperror.InvalidArg("Invalid id")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create attachment directory for message %s: %w", messageID, err)
	}

	out := make([]model.ImageAttachment, 0, len(decoded))
	for i, data := range decoded {
		mt := types[i]
		ext := ImageExtension(mt)
		finalPath := filepath.Join(dir, fmt.Sprintf("%d.%s", i, ext))
		if err := writeFileAtomic(dir, finalPath, data, 0o640); err != nil {
			return nil, fmt.Errorf("store image %d for message %s: %w", i, messageID, err)
		}
		out = append(out, model.ImageAttachment{
			Path:      finalPath,
			MediaType: mt,
		})
	}
	return out, nil
}

// List returns a message's stored image attachments in upload index order.
// Returns an empty slice when IDs are invalid or the directory does not exist,
// while still failing closed if ctx lacks a tenant.
func (s *ImageAttachmentStore) List(ctx context.Context, ownerID, messageID string) ([]model.ImageAttachment, error) {
	tenantDir, err := tenant.Path(ctx, s.root)
	if err != nil {
		return nil, err
	}
	if !validUUID(ownerID) || !validUUID(messageID) {
		return []model.ImageAttachment{}, nil
	}
	dir, err := tenant.SafeJoin(tenantDir, ownerID, messageID)
	if err != nil {
		return []model.ImageAttachment{}, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.ImageAttachment{}, nil
		}
		return nil, fmt.Errorf("list images for message %s: %w", messageID, err)
	}

	type indexedFile struct {
		idx int
		att model.ImageAttachment
	}
	var items []indexedFile
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		idx, mt, ok := parseImageFilename(entry.Name())
		if !ok {
			continue
		}
		items = append(items, indexedFile{
			idx: idx,
			att: model.ImageAttachment{
				Path:      filepath.Join(dir, entry.Name()),
				MediaType: mt,
			},
		})
	}
	slices.SortFunc(items, func(a, b indexedFile) int {
		return cmp.Compare(a.idx, b.idx)
	})

	out := make([]model.ImageAttachment, len(items))
	for i, item := range items {
		out[i] = item.att
	}
	return out, nil
}

// Read loads the stored image at index for (ownerID, messageID), returning
// apperror.NotFound when the image does not exist or IDs are invalid.
func (s *ImageAttachmentStore) Read(ctx context.Context, ownerID, messageID string, index int) (*StoredImage, error) {
	images, err := s.List(ctx, ownerID, messageID)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(images) {
		return nil, apperror.NotFound(fmt.Sprintf("No image %d on message %s", index, messageID))
	}
	att := images[index]
	data, err := os.ReadFile(att.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, apperror.NotFound(fmt.Sprintf("No image %d on message %s", index, messageID))
		}
		return nil, fmt.Errorf("read image %d of message %s: %w", index, messageID, err)
	}
	return &StoredImage{
		Bytes:     data,
		MediaType: att.MediaType,
	}, nil
}

// URLs returns download URLs under basePath (e.g. "/api/v1/sessions/<id>/messages")
// for all images attached to (ownerID, messageID).
func (s *ImageAttachmentStore) URLs(ctx context.Context, basePath, ownerID, messageID string) ([]string, error) {
	images, err := s.List(ctx, ownerID, messageID)
	if err != nil {
		return nil, err
	}
	urls := make([]string, len(images))
	for i := range images {
		urls[i] = fmt.Sprintf("%s/%s/images/%d", basePath, messageID, i)
	}
	return urls, nil
}

// DeleteMessage removes the entire attachment directory for (ownerID, messageID).
func (s *ImageAttachmentStore) DeleteMessage(ctx context.Context, ownerID, messageID string) error {
	tenantDir, err := tenant.Path(ctx, s.root)
	if err != nil {
		return err
	}
	if !validUUID(ownerID) || !validUUID(messageID) {
		return apperror.InvalidArg("Invalid id")
	}
	dir, err := tenant.SafeJoin(tenantDir, ownerID, messageID)
	if err != nil {
		return apperror.InvalidArg("Invalid id")
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("delete attachments for message %s: %w", messageID, err)
	}
	return nil
}

// CleanupTempFiles removes stale *.tmp files older than maxAge inside the
// current tenant's attachment root and returns the number of files deleted.
func (s *ImageAttachmentStore) CleanupTempFiles(ctx context.Context, maxAge time.Duration) (int, error) {
	tenantDir, err := tenant.Path(ctx, s.root)
	if err != nil {
		return 0, err
	}
	if _, err := os.Stat(tenantDir); err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}

	cutoff := time.Now().Add(-maxAge)
	removed := 0
	walkErr := filepath.WalkDir(tenantDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".tmp") {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			if os.IsNotExist(statErr) {
				return nil
			}
			return statErr
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if info.ModTime().Before(cutoff) {
			if rmErr := os.Remove(path); rmErr != nil {
				if os.IsNotExist(rmErr) {
					return nil
				}
				return rmErr
			}
			removed++
		}
		return nil
	})
	return removed, walkErr
}

// SniffImage inspects magic bytes and returns the verified MIME type for
// supported raster image formats (PNG, JPEG, GIF, WebP).
func SniffImage(b []byte) (mediaType string, ok bool) {
	if bytes.HasPrefix(b, pngMagic) {
		return "image/png", true
	}
	if bytes.HasPrefix(b, jpegMagic) {
		return "image/jpeg", true
	}
	if bytes.HasPrefix(b, gif87Magic) || bytes.HasPrefix(b, gif89Magic) {
		return "image/gif", true
	}
	if len(b) >= 12 && bytes.HasPrefix(b, riffMagic) && bytes.Equal(b[8:12], webpMagic) {
		return "image/webp", true
	}
	return "", false
}

// ImageExtension returns the canonical filename extension for a verified MIME type.
func ImageExtension(mediaType string) string {
	switch mediaType {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/gif":
		return "gif"
	default:
		return "webp"
	}
}

func validUUID(id string) bool {
	return uuidPattern.MatchString(id)
}

func parseImageFilename(name string) (idx int, mediaType string, ok bool) {
	base, ext, found := strings.Cut(name, ".")
	if !found || base == "" || strings.ContainsRune(ext, '.') {
		return 0, "", false
	}
	n, err := strconv.Atoi(base)
	if err != nil || n < 0 {
		return 0, "", false
	}
	switch ext {
	case "png":
		return n, "image/png", true
	case "jpg":
		return n, "image/jpeg", true
	case "gif":
		return n, "image/gif", true
	case "webp":
		return n, "image/webp", true
	default:
		return 0, "", false
	}
}

func writeFileAtomic(dir, finalPath string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(dir, filepath.Base(finalPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		cleanup()
		return err
	}
	return nil
}
