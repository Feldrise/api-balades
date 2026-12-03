package ramble_test

import (
	"fmt"
	"net/http"
	"testing"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/testharness"
)

// rambleBeforeZones inserts a ramble as created before the zones, without zone:
// no route creates one any more.
func rambleBeforeZones(t *testing.T, h *testharness.Harness, title string, location *string, meetingPoint *string) *dbmodel.Ramble {
	t.Helper()

	ramble := h.CreateRamble(testharness.RambleOptions{Title: title})
	err := h.DB.Model(&dbmodel.Ramble{}).Where("id = ?", ramble.ID).
		Updates(map[string]any{"zone": "", "location": location, "meeting_point": meetingPoint}).Error
	if err != nil {
		t.Fatalf("removing the zone of the ramble: %v", err)
	}
	return ramble
}

func text(value string) *string {
	return &value
}

func TestStartupClassifiesTheRamblesWithoutZoneByTheirPlace(t *testing.T) {
	h := testharness.New(t)
	expected := map[uint]string{
		rambleBeforeZones(t, h, "Forêt en majuscules", text("FORÊT DE BROCÉLIANDE"), nil).ID:                                 "broceliande",
		rambleBeforeZones(t, h, "Sans accents", text("Foret de broceliande"), nil).ID:                                        "broceliande",
		rambleBeforeZones(t, h, "Rendez-vous en forêt", text("Balade contée"), text("Parking de l'église, Tréhorenteuc")).ID: "broceliande",
		rambleBeforeZones(t, h, "Lieu inconnu", nil, text("Place de l'église, PLELAN-LE-GRAND")).ID:                          "broceliande",
		rambleBeforeZones(t, h, "Paimpont", text("Étang de Paimpont"), nil).ID:                                               "broceliande",
		rambleBeforeZones(t, h, "En ville", text("Parc des Gayeulles, Rennes"), text("Entrée du parc")).ID:                   "rennes",
		rambleBeforeZones(t, h, "Nulle part", nil, nil).ID:                                                                   "rennes",
	}
	classified := h.CreateRamble(testharness.RambleOptions{Title: "Déjà classée", Zone: "rennes"})
	h.DB.Model(&dbmodel.Ramble{}).Where("id = ?", classified.ID).Update("location", "Concoret")
	expected[classified.ID] = "rennes"

	h.MigrateAtStartup()

	for id, zone := range expected {
		var ramble rambleResponse
		h.Do(http.MethodGet, fmt.Sprintf("/rambles/%d", id), nil, "").JSON(t, &ramble)
		if ramble.Zone != zone {
			t.Errorf("%q: expected zone %q, got %q", ramble.Title, zone, ramble.Zone)
		}
	}
}
