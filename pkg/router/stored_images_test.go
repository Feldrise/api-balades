package router_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/testharness"
)

// storeUpload writes a PNG image of width × height pixels as stored before the
// images were shrunk at upload: no route stores one any more.
func storeUpload(t *testing.T, h *testharness.Harness, entityType string, entityID uint, width int, height int) string {
	t.Helper()

	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(pngImage(t, width, height), "data:image/png;base64,"))
	if err != nil {
		t.Fatalf("decoding PNG: %v", err)
	}
	directory := filepath.Join(h.Config.Constants.DataPath, "uploads", entityType, fmt.Sprint(entityID))
	if err := os.MkdirAll(directory, os.ModePerm); err != nil {
		t.Fatalf("creating upload directory: %v", err)
	}
	filename := fmt.Sprintf("%d.png", entityID)
	if err := os.WriteFile(filepath.Join(directory, filename), data, 0644); err != nil {
		t.Fatalf("writing upload: %v", err)
	}
	return filename
}

func storedCover(t *testing.T, h *testharness.Harness, width int, height int) uint {
	t.Helper()

	created := h.CreateRamble(testharness.RambleOptions{})
	cover := storeUpload(t, h, "ramble", created.ID, width, height)
	if err := h.DB.Model(&dbmodel.Ramble{}).Where("id = ?", created.ID).Update("cover_image", cover).Error; err != nil {
		t.Fatalf("setting the cover: %v", err)
	}
	return created.ID
}

// servedCover fetches the cover of the ramble as the app does.
func servedCover(t *testing.T, h *testharness.Harness, id uint) *testharness.Response {
	t.Helper()

	var fetched ramble
	h.Do(http.MethodGet, fmt.Sprintf("/rambles/%d", id), nil, "").JSON(t, &fetched)
	return fetchCover(t, h, fetched)
}

func servedWidth(t *testing.T, response *testharness.Response) int {
	t.Helper()

	width, err := imageWidth(response.Body)
	if err != nil {
		t.Fatalf("decoding served image: %v", err)
	}
	return width
}

func TestStartupShrinksTheStoredCoversTooWideOnce(t *testing.T) {
	h := testharness.New(t)
	wide := storedCover(t, h, 2400, 1200)
	narrow := storedCover(t, h, 800, 600)
	narrowBefore := servedCover(t, h, narrow).Body

	h.ShrinkStoredImagesAtStartup()

	if width := servedWidth(t, servedCover(t, h, wide)); width != 1600 {
		t.Errorf("expected the wide cover shrunk to 1600 pixels, got %d", width)
	}
	decodeJPEG(t, servedCover(t, h, wide))
	if !bytes.Equal(servedCover(t, h, narrow).Body, narrowBefore) {
		t.Errorf("expected the narrow cover left alone")
	}

	wideAfterFirstRun := servedCover(t, h, wide).Body
	h.ShrinkStoredImagesAtStartup()

	if !bytes.Equal(servedCover(t, h, wide).Body, wideAfterFirstRun) {
		t.Errorf("expected the shrunk cover left alone at the next startup")
	}
}

func TestStartupShrinksTheStoredAvatarsTooWide(t *testing.T) {
	h := testharness.New(t)
	guide := h.CreateGuide(h.CreateUser("vera@example.com", "guide"))
	avatar := storeUpload(t, h, "guide", guide.ID, 1000, 500)
	if err := h.DB.Model(&dbmodel.Guide{}).Where("id = ?", guide.ID).Update("avatar", avatar).Error; err != nil {
		t.Fatalf("setting the avatar: %v", err)
	}

	h.ShrinkStoredImagesAtStartup()

	var fetched struct {
		Avatar string `json:"avatar"`
	}
	h.Do(http.MethodGet, fmt.Sprintf("/guides/%d", guide.ID), nil, h.Token(h.CreateUser("admin@example.com", "admin"))).JSON(t, &fetched)
	served := h.Fetch(fmt.Sprintf("/uploads/guide/%d/%s", guide.ID, fetched.Avatar))
	if served.Code != http.StatusOK {
		t.Fatalf("GET avatar %q: expected 200, got %d", fetched.Avatar, served.Code)
	}
	if width := servedWidth(t, served); width != 400 {
		t.Errorf("expected the avatar shrunk to 400 pixels, got %d", width)
	}
}
