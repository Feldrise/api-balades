package ramble

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/helper"
	"feldrise.com/balade/pkg/authentication"
	"feldrise.com/balade/pkg/errors"
	"feldrise.com/balade/pkg/images"
	"feldrise.com/balade/pkg/model"
	"feldrise.com/balade/pkg/notifications/email"
	"feldrise.com/balade/pkg/reservation"
	"github.com/go-chi/chi"
	"github.com/go-chi/render"
	"gorm.io/gorm"
)

// Get godoc
// @Summary Get Ramble
// @Description Get a ramble by ID
// @ID get-ramble
// @Param id path int true "Ramble ID"
// @Success 200 {object} Ramble
// @Failure 400 {string} string "bad request"
// @Failure 401 {string} string "unauthorized"
// @Failure 404 {string} string "not found"
// @Failure 500 {string} string "internal server error"
// @Router /rambles/{id} [get]
func (config *Config) Get(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	// Convert id to uint
	idUint, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	includeUnpublished := canIncludeUnpublished(r)

	dbRamble, err := config.RambleRepository.FindByID(uint(idUint), includeUnpublished)

	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	if dbRamble == nil {
		render.Render(w, r, errors.ErrNotFound())
		return
	}

	render.JSON(w, r, dbRamble.ToModel())
}

// GetAll godoc
// @Summary Get all Rambles
// @Description Get all rambles with optional filters
// @ID get-all-rambles
// @Param is_cancelled query boolean false "Filter by cancellation status"
// @Param type query string false "Filter by ramble type"
// @Param difficulty query string false "Filter by difficulty level"
// @Param zone query string false "Filter by zone" Enums(rennes, broceliande)
// @Param location query string false "Filter by location (partial match)"
// @Param search query string false "Search in title, description, or location"
// @Param date_from query string false "Filter rambles from this date (RFC3339 format)"
// @Param date_to query string false "Filter rambles to this date (RFC3339 format)"
// @Param guide_id query int false "Filter rambles by specific guide ID"
// @Param include_unpublished query boolean false "Include unpublished rambles (requires create:ramble or update:ramble permission)"
// @Success 200 {array} Ramble
// @Failure 400 {string} string "bad request"
// @Failure 401 {string} string "unauthorized"
// @Failure 500 {string} string "internal server error"
// @Router /rambles [get]
func (config *Config) GetAll(w http.ResponseWriter, r *http.Request) {
	queryParams := r.URL.Query()
	filter := &dbmodel.RambleFilter{
		IncludeUnpublished: canIncludeUnpublished(r),
	}

	if len(queryParams) > 0 {

		if isCancelledStr := queryParams.Get("is_cancelled"); isCancelledStr != "" {
			if isCancelled, err := strconv.ParseBool(isCancelledStr); err == nil {
				filter.IsCancelled = &isCancelled
			} else {
				render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("invalid is_cancelled value: %s", isCancelledStr)))
				return
			}
		}

		if rambleType := queryParams.Get("type"); rambleType != "" {
			filter.Type = &rambleType
		}

		if difficulty := queryParams.Get("difficulty"); difficulty != "" {
			filter.Difficulty = &difficulty
		}

		if zone := queryParams.Get("zone"); zone != "" {
			filter.Zone = &zone
		}

		if location := queryParams.Get("location"); location != "" {
			filter.Location = &location
		}

		if search := queryParams.Get("search"); search != "" {
			filter.Search = &search
		}

		if dateFromStr := queryParams.Get("date_from"); dateFromStr != "" {
			if dateFrom, err := time.Parse(time.RFC3339, dateFromStr); err == nil {
				filter.DateFrom = &dateFrom
			} else {
				render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("invalid date_from format: %s", dateFromStr)))
				return
			}
		}

		if dateToStr := queryParams.Get("date_to"); dateToStr != "" {
			if dateTo, err := time.Parse(time.RFC3339, dateToStr); err == nil {
				filter.DateTo = &dateTo
			} else {
				render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("invalid date_to format: %s", dateToStr)))
				return
			}
		}

		if guideIDStr := queryParams.Get("guide_id"); guideIDStr != "" {
			if guideID, err := strconv.ParseUint(guideIDStr, 10, 64); err == nil {
				guideIDUint := uint(guideID)
				filter.GuideID = &guideIDUint
			} else {
				render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("invalid guide_id: %s", guideIDStr)))
				return
			}
		}
	}

	dbRambles, err := config.RambleRepository.FindAll(filter)

	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	rambles := make([]model.Ramble, len(dbRambles))
	for i, dbRamble := range dbRambles {
		rambles[i] = dbRamble.ToModel()
	}

	render.JSON(w, r, rambles)

}

// Create godoc
// @Summary Create Ramble
// @Description Create a new ramble
// @ID create-ramble
// @Accept json
// @Produce json
// @Param ramble body RambleCreatePayload true "Ramble data"
// @Success 201 {object} Ramble
// @Failure 400 {string} string "bad request"
// @Failure 401 {string} string "unauthorized"
// @Failure 500 {string} string "internal server error"
// @Router /rambles [post]
func (config *Config) Create(w http.ResponseWriter, r *http.Request) {
	loggedUser := authentication.ForContext(r.Context())

	if loggedUser == nil {
		render.Render(w, r, errors.ErrUnauthorized("You must be logged in to access this resource"))
		return
	}

	var payload model.RambleCreatePayload

	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	isPaymentEnable := false
	isPaymentRequired := false

	if payload.PaymentEnabled != nil {
		isPaymentEnable = *payload.PaymentEnabled
	}

	if payload.PaymentRequired != nil {
		isPaymentRequired = *payload.PaymentRequired
	}

	var publishedAt *time.Time
	if payload.IsDraft != nil && *payload.IsDraft {
		publishedAt = nil
	} else if payload.PublishedAt != nil {
		publishedAt = payload.PublishedAt
	} else {
		now := time.Now()
		publishedAt = &now
	}

	dbRamble := &dbmodel.Ramble{
		Title:             *payload.Title,
		Description:       payload.Description,
		Type:              *payload.Type,
		Date:              payload.Date,
		Location:          payload.Location,
		Zone:              *payload.Zone,
		MeetingPoint:      payload.MeetingPoint,
		MeetingLatitude:   payload.MeetingLatitude,
		MeetingLongitude:  payload.MeetingLongitude,
		MaxParticipants:   payload.MaxParticipants,
		Difficulty:        *payload.Difficulty,
		EstimatedDuration: payload.EstimatedDuration,
		EquipmentNeeded:   payload.EquipmentNeeded,
		Prerequisites:     payload.Prerequisites,
		PublishedAt:       publishedAt,
		PaymentEnabled:    isPaymentEnable,
		PaymentRequired:   isPaymentRequired,
		PaymentGuideID:    payload.PaymentGuideID,
		Prices:            make([]dbmodel.RamblePrice, len(payload.Prices)),
	}

	for i, price := range payload.Prices {
		dbRamble.Prices[i] = dbmodel.RamblePrice{
			Label:  price.Label,
			Amount: price.Amount,
		}
	}

	// Handle guide associations if provided
	if loggedUser.HasPermission("update:ramble") {
		if len(payload.GuideIDs) > 0 {
			guides := make([]dbmodel.Guide, len(payload.GuideIDs))
			for i, guideID := range payload.GuideIDs {
				guides[i] = dbmodel.Guide{Model: gorm.Model{ID: guideID}}
			}
			dbRamble.Guides = guides
		}
	} else {
		callerGuide, err := config.GuideRepository.FindByUserID(loggedUser.ID)
		if err != nil {
			render.Render(w, r, errors.ErrServerError(err))
			return
		}

		if callerGuide == nil {
			render.Render(w, r, errors.ErrForbidden("guide profile not linked to your account"))
			return
		}

		dbRamble.Guides = []dbmodel.Guide{{Model: gorm.Model{ID: callerGuide.ID}}}
	}

	// Create the ramble first to get the ID
	dbRamble, err := config.RambleRepository.Create(dbRamble)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	// Handle cover image upload if provided
	if payload.CoverImageBase64 != nil && *payload.CoverImageBase64 != "" {
		rambleID := fmt.Sprintf("%d", dbRamble.ID)
		filename, err := helper.SaveBase64Image(*payload.CoverImageBase64, config.Constants.DataPath, "ramble", rambleID, images.CoverMaxWidth)
		if err != nil {
			render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("failed to save cover image: %w", err)))
			return
		}
		dbRamble.CoverImage = &filename
	}

	// Handle additional document upload if provided
	if payload.AdditionalDocumentBase64 != nil && *payload.AdditionalDocumentBase64 != "" {
		rambleID := fmt.Sprintf("%d", dbRamble.ID)
		filename, err := helper.SaveBase64Document(*payload.AdditionalDocumentBase64, config.Constants.DataPath, "ramble", rambleID, "document_")
		if err != nil {
			render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("failed to save additional document: %w", err)))
			return
		}
		dbRamble.AdditionalDocumentsURL = &filename
	}

	// Update the ramble if any files were uploaded
	if (payload.CoverImageBase64 != nil && *payload.CoverImageBase64 != "") ||
		(payload.AdditionalDocumentBase64 != nil && *payload.AdditionalDocumentBase64 != "") {
		dbRamble, err = config.RambleRepository.Update(dbRamble, false)
		if err != nil {
			render.Render(w, r, errors.ErrServerError(err))
			return
		}
	}

	render.Status(r, http.StatusCreated)
	render.JSON(w, r, dbRamble.ToModel())
}

// Update godoc
// @Summary Update an existing ramble
// @Description Update an existing ramble with the provided data. The zone (rennes or broceliande) is required.
// @ID update-ramble
// @Accept json
// @Produce json
// @Param id path int true "Ramble ID"
// @Param ramble body map[string]interface{} true "Ramble data"
// @Success 200 {object} model.Ramble
// @Failure 400 {string} string "bad request"
// @Failure 401 {string} string "unauthorized"
// @Failure 404 {string} string "not found"
// @Failure 500 {string} string "internal server error"
// @Router /rambles/{id} [put]
func (config *Config) Update(w http.ResponseWriter, r *http.Request) {
	loggedUser := authentication.ForContext(r.Context())

	if loggedUser == nil {
		render.Render(w, r, errors.ErrUnauthorized("You must be logged in to access this resource"))
		return
	}

	var data map[string]interface{}

	err := json.NewDecoder(r.Body).Decode(&data)
	if err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	// The zone is required at every modification, as at the creation.
	rawZone, _ := data["zone"].(string)
	zone, err := model.ParseZone(rawZone)
	if err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}
	data["zone"] = string(zone)

	id := chi.URLParam(r, "id")

	// Convert id to uint
	idUint, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	dbRamble, err := config.RambleRepository.FindByID(uint(idUint), true)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	if dbRamble == nil {
		render.Render(w, r, errors.ErrNotFound())
		return
	}

	// Handle guide IDs if provided in the update
	if guideIDsInterface, exists := data["guide_ids"]; exists {
		if loggedUser.HasPermission("update:ramble") {
			if guideIDsSlice, ok := guideIDsInterface.([]interface{}); ok {
				guides := make([]dbmodel.Guide, len(guideIDsSlice))
				for i, guideIDInterface := range guideIDsSlice {
					if guideIDFloat, ok := guideIDInterface.(float64); ok {
						guideID := uint(guideIDFloat)
						guides[i] = dbmodel.Guide{Model: gorm.Model{ID: guideID}}
					}
				}
				dbRamble.Guides = guides
			}
		}
		delete(data, "guide_ids")
	}

	var coverImageBase64 string
	if coverImageInterface, exists := data["cover_image_base64"]; exists {
		if coverImageStr, ok := coverImageInterface.(string); ok {
			coverImageBase64 = coverImageStr
		}
	}

	var additionalDocumentBase64 string
	if additionalDocInterface, exists := data["additional_document_base64"]; exists {
		if additionalDocStr, ok := additionalDocInterface.(string); ok {
			additionalDocumentBase64 = additionalDocStr
		}
	}

	delete(data, "cover_image_base64")
	delete(data, "additional_document_base64")

	helper.ApplyChanges(data, dbRamble)

	if coverImageBase64 != "" {
		rambleID := fmt.Sprintf("%d", dbRamble.ID)
		filename, err := helper.SaveBase64Image(coverImageBase64, config.Constants.DataPath, "ramble", rambleID, images.CoverMaxWidth)
		if err != nil {
			render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("failed to save cover image: %w", err)))
			return
		}
		dbRamble.CoverImage = &filename
	}

	if additionalDocumentBase64 != "" {
		rambleID := fmt.Sprintf("%d", dbRamble.ID)
		filename, err := helper.SaveBase64Document(additionalDocumentBase64, config.Constants.DataPath, "ramble", rambleID, "document_")
		if err != nil {
			render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("failed to save additional document: %w", err)))
			return
		}
		dbRamble.AdditionalDocumentsURL = &filename
	}

	dbRamble, err = config.RambleRepository.Update(dbRamble, true)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	// A raised or removed capacity gives places to the waiting list.
	if err := reservation.New(config.Config).AdmitWaitingList(dbRamble.ID); err != nil {
		log.Printf("Failed to admit the waiting list of ramble %d: %v", dbRamble.ID, err)
	}

	render.JSON(w, r, dbRamble.ToModel())
}

// Duplicate godoc
// @Summary Duplicate a ramble
// @Description Create a copy of an existing ramble with a new date. The copy starts as an unpublished draft.
// @ID duplicate-ramble
// @Accept json
// @Produce json
// @Param id path int true "Ramble ID"
// @Param payload body model.RambleDuplicatePayload false "Optional overrides for the duplicate"
// @Success 201 {object} model.Ramble
// @Failure 400 {string} string "bad request"
// @Failure 401 {string} string "unauthorized"
// @Failure 404 {string} string "not found"
// @Failure 500 {string} string "internal server error"
// @Router /rambles/{id}/duplicate [post]
func (config *Config) Duplicate(w http.ResponseWriter, r *http.Request) {
	loggedUser := authentication.ForContext(r.Context())
	if loggedUser == nil {
		render.Render(w, r, errors.ErrUnauthorized("You must be logged in to access this resource"))
		return
	}

	id := chi.URLParam(r, "id")
	idUint, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	var payload model.RambleDuplicatePayload
	if r.ContentLength > 0 {
		if err := render.Bind(r, &payload); err != nil {
			render.Render(w, r, errors.ErrInvalidRequest(err))
			return
		}
	}

	sourceRamble, err := config.RambleRepository.FindByID(uint(idUint), true)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	if sourceRamble == nil {
		render.Render(w, r, errors.ErrNotFound())
		return
	}

	title := sourceRamble.Title + " (copie)"
	if payload.Title != nil && *payload.Title != "" {
		title = *payload.Title
	}

	newRamble := &dbmodel.Ramble{
		Title:             title,
		Description:       sourceRamble.Description,
		Type:              sourceRamble.Type,
		Date:              payload.Date,
		Location:          sourceRamble.Location,
		Zone:              sourceRamble.Zone,
		MeetingPoint:      sourceRamble.MeetingPoint,
		MeetingLatitude:   sourceRamble.MeetingLatitude,
		MeetingLongitude:  sourceRamble.MeetingLongitude,
		MaxParticipants:   sourceRamble.MaxParticipants,
		Difficulty:        sourceRamble.Difficulty,
		EstimatedDuration: sourceRamble.EstimatedDuration,
		EquipmentNeeded:   sourceRamble.EquipmentNeeded,
		Prerequisites:     sourceRamble.Prerequisites,
		PaymentEnabled:    sourceRamble.PaymentEnabled,
		PaymentRequired:   sourceRamble.PaymentRequired,
		PaymentGuideID:    sourceRamble.PaymentGuideID,
		PublishedAt:       nil,
		Prices:            make([]dbmodel.RamblePrice, len(sourceRamble.Prices)),
		Guides:            make([]dbmodel.Guide, len(sourceRamble.Guides)),
	}

	for i, price := range sourceRamble.Prices {
		newRamble.Prices[i] = dbmodel.RamblePrice{
			Label:  price.Label,
			Amount: price.Amount,
		}
	}

	for i, guide := range sourceRamble.Guides {
		newRamble.Guides[i] = dbmodel.Guide{Model: gorm.Model{ID: guide.ID}}
	}

	createdRamble, err := config.RambleRepository.Create(newRamble)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	if sourceRamble.CoverImage != nil && *sourceRamble.CoverImage != "" {
		filename, err := helper.CopyRambleUpload(config.Constants.DataPath, sourceRamble.ID, createdRamble.ID, *sourceRamble.CoverImage)
		if err != nil {
			render.Render(w, r, errors.ErrServerError(fmt.Errorf("failed to copy cover image: %w", err)))
			return
		}
		createdRamble.CoverImage = &filename
	}

	if sourceRamble.AdditionalDocumentsURL != nil && *sourceRamble.AdditionalDocumentsURL != "" {
		filename, err := helper.CopyRambleUpload(config.Constants.DataPath, sourceRamble.ID, createdRamble.ID, *sourceRamble.AdditionalDocumentsURL)
		if err != nil {
			render.Render(w, r, errors.ErrServerError(fmt.Errorf("failed to copy additional document: %w", err)))
			return
		}
		createdRamble.AdditionalDocumentsURL = &filename
	}

	if createdRamble.CoverImage != nil || createdRamble.AdditionalDocumentsURL != nil {
		createdRamble, err = config.RambleRepository.Update(createdRamble, false)
		if err != nil {
			render.Render(w, r, errors.ErrServerError(err))
			return
		}
	}

	render.Status(r, http.StatusCreated)
	render.JSON(w, r, createdRamble.ToModel())
}

// Delete godoc
// @Summary Delete a ramble
// @Description Delete a ramble by its ID
// @ID delete-ramble
// @Param id path int true "Ramble ID"
// @Success 204
// @Failure 401 {string} string "unauthorized"
// @Failure 404 {string} string "not found"
// @Failure 500 {string} string "internal server error"
// @Router /rambles/{id} [delete]
func (config *Config) Delete(w http.ResponseWriter, r *http.Request) {
	loggedUser := authentication.ForContext(r.Context())

	if loggedUser == nil {
		render.Render(w, r, errors.ErrUnauthorized("You must be logged in to access this resource"))
		return
	}

	id := chi.URLParam(r, "id")

	// Convert id to uint
	idUint, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	dbRamble, err := config.RambleRepository.FindByID(uint(idUint), true)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	if dbRamble == nil {
		render.Render(w, r, errors.ErrNotFound())
		return
	}

	err = config.RambleRepository.Delete(uint(idUint))
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	render.NoContent(w, r)
}

// Cancel godoc
// @Summary Cancel a ramble
// @Description Cancel a ramble with a reason
// @ID cancel-ramble
// @Accept json
// @Produce json
// @Param id path int true "Ramble ID"
// @Param payload body model.RambleCancelPayload true "Cancellation data"
// @Success 200 {object} model.Ramble
// @Failure 400 {string} string "bad request"
// @Failure 401 {string} string "unauthorized"
// @Failure 404 {string} string "not found"
// @Failure 500 {string} string "internal server error"
// @Router /rambles/{id}/cancel [put]
func (config *Config) Cancel(w http.ResponseWriter, r *http.Request) {
	loggedUser := authentication.ForContext(r.Context())

	if loggedUser == nil {
		render.Render(w, r, errors.ErrUnauthorized("You must be logged in to access this resource"))
		return
	}

	id := chi.URLParam(r, "id")

	// Convert id to uint
	idUint, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	var payload model.RambleCancelPayload
	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	dbRamble, err := config.RambleRepository.FindByID(uint(idUint), true)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	if dbRamble == nil {
		render.Render(w, r, errors.ErrNotFound())
		return
	}

	if dbRamble.IsCancelled {
		render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("ramble is already cancelled")))
		return
	}

	// Cancel the ramble
	now := time.Now()
	dbRamble.IsCancelled = true
	dbRamble.CancellationDate = &now
	dbRamble.CancellationReason = payload.Reason

	dbRamble, err = config.RambleRepository.Update(dbRamble, false)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	config.cancelPendingPayments(dbRamble)

	// Tell the bookers of the active reservations
	go config.sendCancellationEmails(dbRamble)

	render.JSON(w, r, dbRamble.ToModel())
}

// cancelPendingPayments cancels the payments of the ramble's reservations not
// paid yet, so that they can no longer be paid. A failure is logged only.
func (config *Config) cancelPendingPayments(ramble *dbmodel.Ramble) {
	reservations, err := config.ReservationRepository.FindAll(&dbmodel.ReservationFilter{RambleID: &ramble.ID})
	if err != nil {
		log.Printf("Failed to get reservations to cancel their payments: %v", err)
		return
	}

	for i := range reservations {
		if err := config.PaymentService.CancelObsoletePayments(&reservations[i]); err != nil {
			log.Printf("Failed to cancel the pending payments of reservation %d: %v", reservations[i].ID, err)
		}
	}
}

// sendCancellationEmails tells the booker of each reservation of the ramble that is not cancelled
func (config *Config) sendCancellationEmails(ramble *dbmodel.Ramble) {
	reservations, err := config.ReservationRepository.FindAll(&dbmodel.ReservationFilter{
		RambleID: &ramble.ID,
		Statuses: []string{dbmodel.ReservationStatusPending, dbmodel.ReservationStatusConfirmed, dbmodel.ReservationStatusWaitingList},
	})
	if err != nil {
		fmt.Printf("Failed to get reservations for cancellation emails: %v\n", err)
		return
	}

	for i := range reservations {
		config.sendCancellationEmail(&reservations[i], ramble)
	}
}

// sendCancellationEmail sends a cancellation email to the booker of a reservation
func (config *Config) sendCancellationEmail(reservation *dbmodel.Reservation, ramble *dbmodel.Ramble) {
	firstName, lastName := reservation.BookerName()
	data := email.RambleCancellationData{
		FirstName:          firstName,
		LastName:           lastName,
		Title:              ramble.Title,
		Date:               email.At(ramble.Date),
		Location:           formatLocation(ramble.Location),
		CancellationReason: formatCancellationReason(ramble.CancellationReason),
		RamblesURL:         config.ApplicationURL + "/balades",
	}

	err := config.EmailService.Send(
		reservation.ContactEmail,
		email.SubjectOn("Balade annulée", data.Date),
		"ramble_cancellation",
		data,
	)

	if err != nil {
		fmt.Printf("Failed to send cancellation email to %s: %v\n", reservation.ContactEmail, err)
	} else {
		fmt.Printf("Sent cancellation email to %s for ramble: %s\n", reservation.ContactEmail, ramble.Title)
	}
}

func formatLocation(location *string) string {
	if location == nil {
		return "Lieu à confirmer"
	}
	return *location
}

func formatCancellationReason(reason *string) string {
	if reason == nil {
		return ""
	}
	return *reason
}

func canIncludeUnpublished(r *http.Request) bool {
	if r.URL.Query().Get("include_unpublished") != "true" {
		return false
	}

	loggedUser := authentication.ForContext(r.Context())
	if loggedUser == nil {
		return false
	}

	return loggedUser.HasPermission("create:ramble") || loggedUser.HasPermission("update:ramble")
}
