package router_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

// pngImage is a PNG image of width × height pixels, as a data URL.
func pngImage(t *testing.T, width int, height int) string {
	t.Helper()

	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			picture.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		t.Fatalf("encoding PNG: %v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
}

type ramble struct {
	ID         uint   `json:"id"`
	CoverImage string `json:"cover_image"`
}

// createRambleWithCover creates a ramble through the API with cover as its cover image.
func createRambleWithCover(t *testing.T, h *testharness.Harness, token string, cover string) ramble {
	t.Helper()

	response := h.Do(http.MethodPost, "/rambles", map[string]any{
		"title":              "Balade en forêt",
		"type":               "Découverte générale",
		"difficulty":         "Facile",
		"zone":               "broceliande",
		"prices":             []map[string]any{{"label": "Adulte", "amount": 10}},
		"cover_image_base64": cover,
	}, token)
	if response.Code != http.StatusCreated {
		t.Fatalf("POST /rambles: expected 201, got %d: %s", response.Code, response.Body)
	}
	var created ramble
	response.JSON(t, &created)
	return created
}

func fetchCover(t *testing.T, h *testharness.Harness, created ramble) *testharness.Response {
	t.Helper()

	response := h.Fetch(fmt.Sprintf("/uploads/ramble/%d/%s", created.ID, created.CoverImage))
	if response.Code != http.StatusOK {
		t.Fatalf("GET cover %q: expected 200, got %d", created.CoverImage, response.Code)
	}
	return response
}

func TestUploadsAreServedWithACacheOfADay(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))
	created := createRambleWithCover(t, h, admin, pngImage(t, 40, 20))

	response := fetchCover(t, h, created)

	if cacheControl := response.Header.Get("Cache-Control"); cacheControl != "public, max-age=86400" {
		t.Errorf("expected Cache-Control %q, got %q", "public, max-age=86400", cacheControl)
	}
}

func TestAMissingUploadIsNotCached(t *testing.T) {
	h := testharness.New(t)

	response := h.Fetch("/uploads/ramble/1/1.jpg")

	if response.Code != http.StatusNotFound || response.Header.Get("Cache-Control") != "" {
		t.Errorf("expected an uncached 404, got %d with Cache-Control %q", response.Code, response.Header.Get("Cache-Control"))
	}
}

// decodeJPEG decodes a served image, failing the test when it is not a JPEG.
func decodeJPEG(t *testing.T, response *testharness.Response) image.Image {
	t.Helper()

	picture, err := jpeg.Decode(bytes.NewReader(response.Body))
	if err != nil {
		t.Fatalf("expected a JPEG image: %v", err)
	}
	return picture
}

func TestACoverIsStoredAsAJPEGOfAtMost1600PixelsWide(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))

	for _, size := range []struct{ width, height, expectedWidth, expectedHeight int }{
		{2400, 1200, 1600, 800},
		{800, 600, 800, 600},
	} {
		created := createRambleWithCover(t, h, admin, pngImage(t, size.width, size.height))

		bounds := decodeJPEG(t, fetchCover(t, h, created)).Bounds()

		if bounds.Dx() != size.expectedWidth || bounds.Dy() != size.expectedHeight {
			t.Errorf("cover of %d×%d: expected %d×%d, got %d×%d", size.width, size.height, size.expectedWidth, size.expectedHeight, bounds.Dx(), bounds.Dy())
		}
	}
}

func TestAGuideAvatarIsStoredAsAJPEGOfAtMost400PixelsWide(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))

	response := h.Do(http.MethodPost, "/guides", map[string]any{
		"first_name":    "Vera",
		"last_name":     "Martin",
		"email":         "vera@example.com",
		"avatar_base64": pngImage(t, 1000, 500),
	}, admin)
	if response.Code != http.StatusCreated {
		t.Fatalf("POST /guides: expected 201, got %d: %s", response.Code, response.Body)
	}
	var guide struct {
		ID     uint   `json:"id"`
		Avatar string `json:"avatar"`
	}
	response.JSON(t, &guide)

	avatar := h.Fetch(fmt.Sprintf("/uploads/guide/%d/%s", guide.ID, guide.Avatar))
	if avatar.Code != http.StatusOK {
		t.Fatalf("GET avatar %q: expected 200, got %d", guide.Avatar, avatar.Code)
	}
	if bounds := decodeJPEG(t, avatar).Bounds(); bounds.Dx() != 400 || bounds.Dy() != 200 {
		t.Errorf("expected an avatar of 400×200, got %d×%d", bounds.Dx(), bounds.Dy())
	}
}

// imageWidth is the width of an encoded PNG or JPEG image.
func imageWidth(data []byte) (int, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	return config.Width, err
}
