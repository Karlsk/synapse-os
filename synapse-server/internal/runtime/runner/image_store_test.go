package runner_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

const (
	testOwnerUUID = "11111111-2222-3333-4444-555555555555"
	testMsgUUID   = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
)

func tenantCtx(t *testing.T, companyID string) context.Context {
	t.Helper()
	ctx, err := tenant.WithCompany(context.Background(), companyID)
	if err != nil {
		t.Fatalf("WithCompany(%q): %v", companyID, err)
	}
	return ctx
}

func sampleImages() (pngBytes, jpegBytes, gifBytes, webpBytes []byte) {
	pngBytes = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x01}
	jpegBytes = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	gifBytes = []byte{'G', 'I', 'F', '8', '9', 'a', 0x01, 0x00}
	webpBytes = []byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}
	return
}

func TestSniffImageAndExtension(t *testing.T) {
	t.Parallel()

	pngB, jpegB, gifB, webpB := sampleImages()
	cases := []struct {
		name    string
		data    []byte
		wantMT  string
		wantOK  bool
		wantExt string
	}{
		{"png", pngB, "image/png", true, "png"},
		{"jpeg", jpegB, "image/jpeg", true, "jpg"},
		{"gif", gifB, "image/gif", true, "gif"},
		{"webp", webpB, "image/webp", true, "webp"},
		{"svg_rejected", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "", false, ""},
		{"html_rejected", []byte(`<html><body>hi</body></html>`), "", false, ""},
		{"short_riff_rejected", []byte("RIFF1234WEB"), "", false, ""},
		{"empty_rejected", nil, "", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mt, ok := runner.SniffImage(tc.data)
			if ok != tc.wantOK || mt != tc.wantMT {
				t.Fatalf("SniffImage = (%q, %v), want (%q, %v)", mt, ok, tc.wantMT, tc.wantOK)
			}
			if ok {
				if ext := runner.ImageExtension(mt); ext != tc.wantExt {
					t.Fatalf("ImageExtension(%q) = %q, want %q", mt, ext, tc.wantExt)
				}
			}
		})
	}
}

func TestImageAttachmentStoreSaveListReadURLsAndIsolation(t *testing.T) {
	t.Parallel()

	store := runner.NewImageAttachmentStore(t.TempDir())
	ctxA := tenantCtx(t, "acme")
	ctxB := tenantCtx(t, "globex")
	pngB, jpegB, gifB, webpB := sampleImages()

	// Save all 4 raster formats with intentionally spoofed MediaTypes; magic bytes must win.
	uploads := []model.ImageUpload{
		{MediaType: "image/svg+xml", Data: base64.StdEncoding.EncodeToString(pngB)},
		{MediaType: "text/html", Data: base64.StdEncoding.EncodeToString(jpegB)},
		{MediaType: "application/javascript", Data: base64.StdEncoding.EncodeToString(gifB)},
		{MediaType: "", Data: base64.StdEncoding.EncodeToString(webpB)},
	}
	saved, err := store.Save(ctxA, testOwnerUUID, testMsgUUID, uploads)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	wantTypes := []string{"image/png", "image/jpeg", "image/gif", "image/webp"}
	wantExts := []string{".png", ".jpg", ".gif", ".webp"}
	if len(saved) != 4 {
		t.Fatalf("saved count = %d, want 4", len(saved))
	}
	for i, att := range saved {
		if att.MediaType != wantTypes[i] {
			t.Fatalf("saved[%d].MediaType = %q, want %q", i, att.MediaType, wantTypes[i])
		}
		if filepath.Ext(att.Path) != wantExts[i] {
			t.Fatalf("saved[%d].Path = %q, want ext %q", i, att.Path, wantExts[i])
		}
		info, statErr := os.Stat(att.Path)
		if statErr != nil {
			t.Fatalf("stat %s: %v", att.Path, statErr)
		}
		if perm := info.Mode().Perm(); perm != 0o640 {
			t.Fatalf("saved[%d] perm = %04o, want 0640", i, perm)
		}
	}

	// List returns upload order.
	listed, err := store.List(ctxA, testOwnerUUID, testMsgUUID)
	if err != nil || len(listed) != 4 {
		t.Fatalf("List = (%d, %v), want (4, nil)", len(listed), err)
	}
	for i := range listed {
		if listed[i].MediaType != wantTypes[i] {
			t.Fatalf("listed[%d].MediaType = %q, want %q", i, listed[i].MediaType, wantTypes[i])
		}
	}

	// Read returns exact bytes and sniffed MediaType.
	gotImg, err := store.Read(ctxA, testOwnerUUID, testMsgUUID, 2)
	if err != nil {
		t.Fatalf("Read(2): %v", err)
	}
	if !bytes.Equal(gotImg.Bytes, gifB) || gotImg.MediaType != "image/gif" {
		t.Fatalf("Read(2) = (%x, %q), want (%x, image/gif)", gotImg.Bytes, gotImg.MediaType, gifB)
	}

	// URLs generates canonical paths.
	urls, err := store.URLs(ctxA, "/api/v1/sessions/"+testOwnerUUID+"/messages", testOwnerUUID, testMsgUUID)
	if err != nil || len(urls) != 4 {
		t.Fatalf("URLs = (%v, %v), want 4 items", urls, err)
	}
	wantURL0 := "/api/v1/sessions/" + testOwnerUUID + "/messages/" + testMsgUUID + "/images/0"
	if urls[0] != wantURL0 {
		t.Fatalf("urls[0] = %q, want %q", urls[0], wantURL0)
	}

	// Cross-tenant isolation: Tenant B sees empty List and 404 on Read.
	bList, err := store.List(ctxB, testOwnerUUID, testMsgUUID)
	if err != nil || len(bList) != 0 {
		t.Fatalf("Tenant B List = (%v, %v), want empty", bList, err)
	}
	_, err = store.Read(ctxB, testOwnerUUID, testMsgUUID, 0)
	if apperror.CodeOf(err) != apperror.CodeNotFound || err.Error() != "No image 0 on message "+testMsgUUID {
		t.Fatalf("Tenant B Read err = (%v, %q), want NotFound", apperror.CodeOf(err), err)
	}

	// Out-of-bounds Read returns NotFound with exact message.
	_, err = store.Read(ctxA, testOwnerUUID, testMsgUUID, 9)
	if apperror.CodeOf(err) != apperror.CodeNotFound || err.Error() != "No image 9 on message "+testMsgUUID {
		t.Fatalf("OOB Read err = (%v, %q)", apperror.CodeOf(err), err)
	}
	_, err = store.Read(ctxA, testOwnerUUID, testMsgUUID, -1)
	if apperror.CodeOf(err) != apperror.CodeNotFound {
		t.Fatalf("negative index Read err = %v, want NotFound", err)
	}
}

func TestImageAttachmentStoreValidationSecurityAndFailClosed(t *testing.T) {
	t.Parallel()

	store := runner.NewImageAttachmentStore(t.TempDir())
	ctx := tenantCtx(t, "acme")
	pngB, _, _, _ := sampleImages()
	validPNG := model.ImageUpload{Data: base64.StdEncoding.EncodeToString(pngB)}

	// 1. Fail-Closed when tenant context is missing on all methods.
	noTenant := context.Background()
	if _, err := store.Save(noTenant, testOwnerUUID, testMsgUUID, nil); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("Save(no tenant) = %v, want ErrMissingTenant", err)
	}
	if _, err := store.List(noTenant, testOwnerUUID, testMsgUUID); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("List(no tenant) = %v, want ErrMissingTenant", err)
	}
	if _, err := store.Read(noTenant, testOwnerUUID, testMsgUUID, 0); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("Read(no tenant) = %v, want ErrMissingTenant", err)
	}
	if _, err := store.URLs(noTenant, "/p", testOwnerUUID, testMsgUUID); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("URLs(no tenant) = %v, want ErrMissingTenant", err)
	}
	if err := store.DeleteMessage(noTenant, testOwnerUUID, testMsgUUID); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("DeleteMessage(no tenant) = %v, want ErrMissingTenant", err)
	}
	if _, err := store.CleanupTempFiles(noTenant, time.Minute); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("CleanupTempFiles(no tenant) = %v, want ErrMissingTenant", err)
	}

	// 2. Reject > 5 images.
	six := []model.ImageUpload{validPNG, validPNG, validPNG, validPNG, validPNG, validPNG}
	if _, err := store.Save(ctx, testOwnerUUID, testMsgUUID, six); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "At most 5 images per message" {
		t.Fatalf(">5 images err = (%v, %v)", apperror.CodeOf(err), err)
	}

	// 3. Reject invalid base64.
	if _, err := store.Save(ctx, testOwnerUUID, testMsgUUID, []model.ImageUpload{{Data: "%%%not-base64%%%"}}); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "Image is not valid base64" {
		t.Fatalf("bad base64 err = (%v, %v)", apperror.CodeOf(err), err)
	}

	// 4. Reject > 5 MiB image.
	oversized := make([]byte, runner.MaxImageBytes+1)
	copy(oversized, pngB)
	if _, err := store.Save(ctx, testOwnerUUID, testMsgUUID, []model.ImageUpload{{Data: base64.StdEncoding.EncodeToString(oversized)}}); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "Image exceeds 5 MB" {
		t.Fatalf(">5 MiB err = (%v, %v)", apperror.CodeOf(err), err)
	}

	// 5. Reject disguised SVG & verify atomic all-or-nothing (no partial 0.png left on disk).
	svgUpload := model.ImageUpload{
		MediaType: "image/png",
		Data:      base64.StdEncoding.EncodeToString([]byte("<svg></svg>")),
	}
	if _, err := store.Save(ctx, testOwnerUUID, testMsgUUID, []model.ImageUpload{validPNG, svgUpload}); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "Only PNG, JPEG, GIF and WebP images are supported" {
		t.Fatalf("SVG err = (%v, %v)", apperror.CodeOf(err), err)
	}
	if listed, err := store.List(ctx, testOwnerUUID, testMsgUUID); err != nil || len(listed) != 0 {
		t.Fatalf("expected atomic rollback leaving 0 stored files, got %v (err=%v)", listed, err)
	}

	// 6. Reject path traversal & malformed UUIDs.
	for _, badID := range []string{"../escape", "not-a-uuid", "------------------------------------", ""} {
		if _, err := store.Save(ctx, badID, testMsgUUID, []model.ImageUpload{validPNG}); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "Invalid id" {
			t.Fatalf("Save(bad ownerID %q) = (%v, %v), want Invalid id", badID, apperror.CodeOf(err), err)
		}
		if err := store.DeleteMessage(ctx, testOwnerUUID, badID); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "Invalid id" {
			t.Fatalf("DeleteMessage(bad msgID %q) = (%v, %v), want Invalid id", badID, apperror.CodeOf(err), err)
		}
		if list, err := store.List(ctx, badID, testMsgUUID); err != nil || len(list) != 0 {
			t.Fatalf("List(bad ownerID %q) = (%v, %v), want empty nil err", badID, list, err)
		}
		if _, err := store.Read(ctx, badID, testMsgUUID, 0); apperror.CodeOf(err) != apperror.CodeNotFound {
			t.Fatalf("Read(bad ownerID %q) = %v, want NotFound", badID, err)
		}
	}
}

func TestImageAttachmentStoreDeleteMessageAndCleanupTempFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store := runner.NewImageAttachmentStore(root)
	ctx := tenantCtx(t, "acme")
	pngB, _, _, _ := sampleImages()

	// CleanupTempFiles on non-existent tenant dir is a clean no-op.
	if n, err := store.CleanupTempFiles(ctx, time.Minute); err != nil || n != 0 {
		t.Fatalf("CleanupTempFiles(empty) = (%d, %v), want (0, nil)", n, err)
	}

	saved, err := store.Save(ctx, testOwnerUUID, testMsgUUID, []model.ImageUpload{
		{Data: base64.StdEncoding.EncodeToString(pngB)},
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	msgDir := filepath.Dir(saved[0].Path)

	// Plant one stale .tmp file and one fresh .tmp file inside msgDir.
	staleTmp := filepath.Join(msgDir, "0.png.stale.tmp")
	freshTmp := filepath.Join(msgDir, "1.png.fresh.tmp")
	if err := os.WriteFile(staleTmp, []byte("partial"), 0o640); err != nil {
		t.Fatalf("write staleTmp: %v", err)
	}
	if err := os.WriteFile(freshTmp, []byte("partial"), 0o640); err != nil {
		t.Fatalf("write freshTmp: %v", err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(staleTmp, oldTime, oldTime); err != nil {
		t.Fatalf("chtimes staleTmp: %v", err)
	}

	// List must ignore .tmp files.
	listed, err := store.List(ctx, testOwnerUUID, testMsgUUID)
	if err != nil || len(listed) != 1 {
		t.Fatalf("List with tmp files = (%d, %v), want (1, nil)", len(listed), err)
	}

	// CleanupTempFiles removes only stale .tmp.
	removed, err := store.CleanupTempFiles(ctx, time.Hour)
	if err != nil || removed != 1 {
		t.Fatalf("CleanupTempFiles = (%d, %v), want (1, nil)", removed, err)
	}
	if _, err := os.Stat(staleTmp); !os.IsNotExist(err) {
		t.Fatalf("expected staleTmp deleted, stat err=%v", err)
	}
	if _, err := os.Stat(freshTmp); err != nil {
		t.Fatalf("expected freshTmp preserved, stat err=%v", err)
	}
	if _, err := os.Stat(saved[0].Path); err != nil {
		t.Fatalf("expected committed image preserved, stat err=%v", err)
	}

	// DeleteMessage deletes the entire message directory.
	if err := store.DeleteMessage(ctx, testOwnerUUID, testMsgUUID); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if _, err := os.Stat(msgDir); !os.IsNotExist(err) {
		t.Fatalf("expected msgDir deleted, stat err=%v", err)
	}
	if after, err := store.List(ctx, testOwnerUUID, testMsgUUID); err != nil || len(after) != 0 {
		t.Fatalf("List after DeleteMessage = (%v, %v), want empty", after, err)
	}
}
