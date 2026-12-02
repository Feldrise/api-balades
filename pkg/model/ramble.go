package model

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Zone is a zone a ramble takes place in. A Zone obtained from ParseZone or
// decoded from JSON is always one of the Zones.
type Zone string

// The zones of a ramble. Adding one needs an update of the API and of the app.
const (
	ZoneRennes      Zone = "rennes"
	ZoneBroceliande Zone = "broceliande"
)

// Zones are the zones a ramble can take place in.
var Zones = []Zone{ZoneRennes, ZoneBroceliande}

// ErrInvalidZone is returned for a missing zone or a zone out of Zones.
var ErrInvalidZone = errors.New("zone is required, one of: rennes, broceliande")

// ParseZone returns the zone named by value, or ErrInvalidZone when value is
// not one of the Zones.
func ParseZone(value string) (Zone, error) {
	for _, zone := range Zones {
		if string(zone) == value {
			return zone, nil
		}
	}
	return "", ErrInvalidZone
}

// UnmarshalJSON accepts only a string naming one of the Zones.
func (z *Zone) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return ErrInvalidZone
	}
	zone, err := ParseZone(value)
	if err != nil {
		return err
	}
	*z = zone
	return nil
}

type RamblePrice struct {
	Label  string  `json:"label"`
	Amount float64 `json:"amount"`
}

type Ramble struct {
	ID        uint      `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Title                  string        `json:"title"`
	Description            *string       `json:"description,omitempty"`
	Type                   string        `json:"type"`
	Date                   *time.Time    `json:"date,omitempty"`
	Location               *string       `json:"location,omitempty"`
	Zone                   Zone          `json:"zone" enums:"rennes,broceliande"`
	MeetingPoint           *string       `json:"meeting_point,omitempty"`
	MeetingLatitude        *float64      `json:"meeting_latitude,omitempty"`
	MeetingLongitude       *float64      `json:"meeting_longitude,omitempty"`
	MaxParticipants        *int          `json:"max_participants,omitempty"`
	Prices                 []RamblePrice `json:"prices"`
	Difficulty             string        `json:"difficulty"`
	EstimatedDuration      *string       `json:"estimated_duration,omitempty"` // store as HH:MM:SS
	EquipmentNeeded        *string       `json:"equipment_needed,omitempty"`
	Prerequisites          *string       `json:"prerequisites,omitempty"`
	CoverImage             *string       `json:"cover_image,omitempty"`
	AdditionalDocumentsURL *string       `json:"additional_documents_url,omitempty"`
	PublishedAt            *time.Time    `json:"published_at,omitempty"`
	IsCancelled            bool          `json:"is_cancelled"`
	CancellationDate       *time.Time    `json:"cancellation_date,omitempty"`
	CancellationReason     *string       `json:"cancellation_reason,omitempty"`
	Guides                 []Guide       `json:"guides,omitempty"`
	PlacesLeft             *int          `json:"places_left,omitempty"`
	// MaxParticipantsPerReservation is the capacity, or a safeguard when the ramble is unlimited.
	MaxParticipantsPerReservation int `json:"max_participants_per_reservation"`

	// Payment fields
	PaymentGuideID  *uint  `json:"payment_guide_id,omitempty"`
	PaymentEnabled  bool   `json:"payment_enabled"`
	PaymentRequired bool   `json:"payment_required"`
	PaymentGuide    *Guide `json:"payment_guide,omitempty"`
} // @name Ramble

type RambleCreatePayload struct {
	Title                    *string       `json:"title" binding:"required"`
	Description              *string       `json:"description,omitempty"`
	Type                     *string       `json:"type" binding:"required"`
	Date                     *time.Time    `json:"date,omitempty"`
	Location                 *string       `json:"location,omitempty"`
	Zone                     *Zone         `json:"zone" binding:"required" enums:"rennes,broceliande"`
	MeetingPoint             *string       `json:"meeting_point,omitempty"`
	MeetingLatitude          *float64      `json:"meeting_latitude,omitempty"`
	MeetingLongitude         *float64      `json:"meeting_longitude,omitempty"`
	MaxParticipants          *int          `json:"max_participants,omitempty"`
	Difficulty               *string       `json:"difficulty" binding:"required"`
	EstimatedDuration        *string       `json:"estimated_duration,omitempty"` // store as HH:MM:SS
	EquipmentNeeded          *string       `json:"equipment_needed,omitempty"`
	Prerequisites            *string       `json:"prerequisites,omitempty"`
	CoverImageBase64         *string       `json:"cover_image_base64,omitempty"`         // Base64 encoded cover image
	AdditionalDocumentBase64 *string       `json:"additional_document_base64,omitempty"` // Base64 encoded document
	GuideIDs                 []uint        `json:"guide_ids,omitempty"`                  // Array of guide IDs
	Prices                   []RamblePrice `json:"prices" binding:"required"`

	// Payment fields
	PaymentGuideID  *uint      `json:"payment_guide_id,omitempty"`
	PaymentEnabled  *bool      `json:"payment_enabled,omitempty"`
	PaymentRequired *bool      `json:"payment_required,omitempty"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`
	IsDraft         *bool      `json:"is_draft,omitempty"`
} // @name RambleCreatePayload

func (rb *RambleCreatePayload) Bind(r *http.Request) error {
	if rb.Title == nil {
		return errors.New("title is required")
	}

	if rb.Type == nil {
		return errors.New("type is required")
	}

	if rb.Difficulty == nil {
		return errors.New("difficulty is required")
	}

	if rb.Zone == nil {
		return ErrInvalidZone
	}

	if len(rb.Prices) == 0 {
		return errors.New("at least one price is required")
	}

	return nil
}

type RambleDuplicatePayload struct {
	Date  *time.Time `json:"date,omitempty"`
	Title *string    `json:"title,omitempty"`
} // @name RambleDuplicatePayload

func (rd *RambleDuplicatePayload) Bind(r *http.Request) error {
	return nil
}

type RambleCancelPayload struct {
	Reason *string `json:"reason" binding:"required"`
} // @name RambleCancelPayload

func (rc *RambleCancelPayload) Bind(r *http.Request) error {
	if rc.Reason == nil || *rc.Reason == "" {
		return errors.New("cancellation reason is required")
	}

	return nil
}
