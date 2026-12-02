package ramble_test

import (
	"fmt"
	"net/http"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

type rambleResponse struct {
	ID    uint   `json:"id"`
	Title string `json:"title"`
	Zone  string `json:"zone"`
}

func newRamblePayload(title string, zone any) map[string]any {
	payload := map[string]any{
		"title":      title,
		"type":       "Découverte générale",
		"difficulty": "Facile",
		"prices":     []map[string]any{{"label": "Adulte", "amount": 10}},
	}
	if zone != nil {
		payload["zone"] = zone
	}
	return payload
}

func TestARambleIsCreatedOnlyInAKnownZone(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))

	for _, zone := range []any{nil, "", "nantes", "Rennes"} {
		response := h.Do(http.MethodPost, "/rambles", newRamblePayload("Balade sans zone", zone), admin)
		if response.Code != http.StatusBadRequest {
			t.Errorf("zone %v: expected 400, got %d: %s", zone, response.Code, response.Body)
		}
	}

	response := h.Do(http.MethodPost, "/rambles", newRamblePayload("Balade en forêt", "broceliande"), admin)
	if response.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", response.Code, response.Body)
	}
	var created rambleResponse
	response.JSON(t, &created)
	if created.Zone != "broceliande" {
		t.Errorf("expected the created ramble in zone broceliande, got %q", created.Zone)
	}

	var fetched rambleResponse
	h.Do(http.MethodGet, fmt.Sprintf("/rambles/%d", created.ID), nil, "").JSON(t, &fetched)
	if fetched.Zone != "broceliande" {
		t.Errorf("expected the public ramble in zone broceliande, got %q", fetched.Zone)
	}
}

func TestARambleIsModifiedOnlyInAKnownZone(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))
	ramble := h.CreateRamble(testharness.RambleOptions{Title: "Balade des oiseaux"})
	path := fmt.Sprintf("/rambles/%d", ramble.ID)

	for _, zone := range []any{nil, "", "nantes"} {
		changes := map[string]any{"title": "Balade modifiée"}
		if zone != nil {
			changes["zone"] = zone
		}
		if response := h.Do(http.MethodPut, path, changes, admin); response.Code != http.StatusBadRequest {
			t.Errorf("zone %v: expected 400, got %d: %s", zone, response.Code, response.Body)
		}
	}

	response := h.Do(http.MethodPut, path, map[string]any{"title": "Balade modifiée", "zone": "rennes"}, admin)
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body)
	}
	var fetched rambleResponse
	h.Do(http.MethodGet, path, nil, "").JSON(t, &fetched)
	if fetched.Zone != "rennes" || fetched.Title != "Balade modifiée" {
		t.Errorf("expected the ramble modified in zone rennes, got %+v", fetched)
	}
}

func TestThePublicCatalogueFiltersByZone(t *testing.T) {
	h := testharness.New(t)
	h.CreateRamble(testharness.RambleOptions{Title: "Balade en forêt", Zone: "broceliande"})
	h.CreateRamble(testharness.RambleOptions{Title: "Balade au bord de la Vilaine", Zone: "rennes"})

	response := h.Do(http.MethodGet, "/rambles?zone=broceliande", nil, "")
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body)
	}
	var rambles []rambleResponse
	response.JSON(t, &rambles)
	if len(rambles) != 1 || rambles[0].Title != "Balade en forêt" || rambles[0].Zone != "broceliande" {
		t.Errorf("expected only the ramble of Brocéliande, got %+v", rambles)
	}
}

func TestADuplicatedRambleKeepsItsZone(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))
	ramble := h.CreateRamble(testharness.RambleOptions{Title: "Balade au bord de la Vilaine", Zone: "rennes"})

	response := h.Do(http.MethodPost, fmt.Sprintf("/rambles/%d/duplicate", ramble.ID), nil, admin)
	if response.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", response.Code, response.Body)
	}
	var duplicate rambleResponse
	response.JSON(t, &duplicate)
	if duplicate.Zone != "rennes" {
		t.Errorf("expected the duplicate in zone rennes, got %q", duplicate.Zone)
	}
}
