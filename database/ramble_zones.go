package database

import (
	"log"
	"regexp"
	"strings"
	"unicode"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/model"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
)

// broceliandePlaces are the words, without accents and in lower case, naming
// the forest of Brocéliande, its communes and its places. A ramble whose
// location or meeting point contains one of them takes place in Brocéliande.
var broceliandePlaces = []string{
	"broceliande",
	"paimpont",
	"concoret",
	"trehorenteuc",
	"plelan",
	"saint peran",
	"maxent",
	"treffendel",
	"monterfil",
	"iffendic",
	"beignon",
	"campeneac",
	"neant sur yvel",
	"mauron",
	"gael",
	"muel",
	"val sans retour",
	"barenton",
	"comper",
}

var nonAlphanumeric = regexp.MustCompile(`[^a-z0-9]+`)

// normalizePlace removes the accents, the case and the punctuation of a place,
// and surrounds its words with spaces, so that a whole word is found with " word ".
func normalizePlace(place string) string {
	withoutAccents, _, _ := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), place)
	return " " + strings.TrimSpace(nonAlphanumeric.ReplaceAllString(strings.ToLower(withoutAccents), " ")) + " "
}

// zoneOfPlaces is the zone deduced from the places of a ramble: Brocéliande
// when one names a place of the forest, Rennes otherwise.
func zoneOfPlaces(places ...*string) model.Zone {
	for _, place := range places {
		if place == nil {
			continue
		}
		normalized := normalizePlace(*place)
		for _, word := range broceliandePlaces {
			if strings.Contains(normalized, " "+word+" ") {
				return model.ZoneBroceliande
			}
		}
	}
	return model.ZoneRennes
}

// MigrateRambleZones gives a zone to the rambles created before the zones,
// deduced from their location and meeting point. It runs at every startup and
// leaves the rambles with a zone alone.
func MigrateRambleZones(database *gorm.DB) error {
	var rambles []dbmodel.Ramble
	if err := database.Unscoped().Select("id", "location", "meeting_point").Where("zone = ''").Find(&rambles).Error; err != nil {
		return err
	}

	for _, ramble := range rambles {
		zone := zoneOfPlaces(ramble.Location, ramble.MeetingPoint)
		if err := database.Unscoped().Model(&dbmodel.Ramble{}).Where("id = ?", ramble.ID).UpdateColumn("zone", zone).Error; err != nil {
			return err
		}
	}

	if len(rambles) > 0 {
		log.Printf("Classified %d rambles without zone", len(rambles))
	}
	return nil
}
