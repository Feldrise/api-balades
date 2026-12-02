package dbmodel

import (
	"context"
	"errors"
	"math"
	"time"

	"feldrise.com/balade/pkg/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Reservation statuses. The status applies to the whole reservation.
const (
	ReservationStatusPending     = "pending"
	ReservationStatusConfirmed   = "confirmed"
	ReservationStatusWaitingList = "waiting_list"
	ReservationStatusCancelled   = "cancelled"
)

// Reservation is the commitment of a booker for one or more participants to a ramble.
// It is never split: its status applies to all its participants.
type Reservation struct {
	gorm.Model

	RambleID uint `gorm:"not null;index"`
	// UserID is the account of the booker, found or created from the contact email.
	UserID       uint   `gorm:"not null;index"`
	ContactEmail string `gorm:"not null;index"`

	// Status is pending, confirmed, waiting_list or cancelled.
	Status               string `gorm:"not null;default:'pending';index"`
	ConfirmationDeadline *time.Time
	ConfirmationDate     *time.Time
	CancellationDate     *time.Time
	CancellationReason   *string

	// Legacy registration or group this reservation was migrated from.
	LegacyRegistrationID *uint `gorm:"uniqueIndex"`
	LegacyGroupID        *uint `gorm:"uniqueIndex"`

	// Foreign Objects
	Ramble       Ramble        `gorm:"foreignKey:RambleID"`
	User         User          `gorm:"foreignKey:UserID"`
	Participants []Participant `gorm:"foreignKey:ReservationID"`
	Payments     []Payment     `gorm:"foreignKey:ReservationID"`
	// GiftVoucherUses are the amounts taken from gift vouchers to pay it.
	GiftVoucherUses []GiftVoucherUse `gorm:"foreignKey:ReservationID"`
}

// Participant is a person attending a ramble under a reservation.
type Participant struct {
	gorm.Model

	ReservationID uint   `gorm:"not null;index"`
	FirstName     string `gorm:"not null"`
	LastName      string `gorm:"not null"`
	// PriceLabel is one of the ramble's price labels, empty when the ramble has no price.
	PriceLabel string `gorm:"not null;default:''"`
	// IsBooker marks the participant who is the booker themself.
	IsBooker bool `gorm:"not null;default:false"`

	// Present is the presence of the participant at the ramble: nil while not
	// marked, true when present, false when absent.
	Present *bool
	// PresenceMarkedAt is when the presence was last changed, as the guide's
	// phone recorded it: the latest change wins over one made earlier.
	PresenceMarkedAt *time.Time
	// PresenceMarkedByID is the account that last changed the presence.
	PresenceMarkedByID *uint
}

// BookerName is the name of the booker, from their participant line or else
// their account. It requires the Participants and the User profile to be loaded.
func (r *Reservation) BookerName() (firstName string, lastName string) {
	for _, participant := range r.Participants {
		if participant.IsBooker {
			return participant.FirstName, participant.LastName
		}
	}

	if r.User.UserProfile.LastName != nil {
		lastName = *r.User.UserProfile.LastName
	}
	return r.User.UserProfile.FirstName, lastName
}

// TakesPlaces reports whether the reservation's participants occupy places on the ramble.
func (r *Reservation) TakesPlaces() bool {
	return r.Status == ReservationStatusPending || r.Status == ReservationStatusConfirmed
}

// OccupiedPlaces counts the participants of the reservations that take places
// (pending or confirmed). It is the single computation of occupied places.
func OccupiedPlaces(reservations []Reservation) int {
	occupied := 0
	for _, reservation := range reservations {
		if reservation.TakesPlaces() {
			occupied += len(reservation.Participants)
		}
	}
	return occupied
}

// PriceAmount returns the amount in euros of the price labelled label, 0 when unknown.
func (rm *Ramble) PriceAmount(label string) float64 {
	for _, price := range rm.Prices {
		if price.Label == label {
			return price.Amount
		}
	}
	return 0
}

// PriceMissing reports whether the participant's price is unknown: the ramble
// has prices but none is labelled label, as for participants migrated from a
// ramble with several prices.
func (rm *Ramble) PriceMissing(label string) bool {
	if len(rm.Prices) == 0 {
		return false
	}
	for _, price := range rm.Prices {
		if price.Label == label {
			return false
		}
	}
	return true
}

// HasMissingPrices reports whether a participant of the reservation has an unknown price.
func (r *Reservation) HasMissingPrices() bool {
	for _, participant := range r.Participants {
		if r.Ramble.PriceMissing(participant.PriceLabel) {
			return true
		}
	}
	return false
}

// HasSuccessfulPayment reports whether the reservation keeps an amount paid,
// by card or gift voucher: a payment succeeded and not entirely refunded, or a
// use of a voucher not entirely recredited.
func (r *Reservation) HasSuccessfulPayment() bool {
	return r.AmountPaid() > 0
}

// AmountPaid returns the amount in cents paid and kept: by card and by gift
// voucher.
func (r *Reservation) AmountPaid() int64 {
	return r.AmountPaidByCard() + r.AmountPaidByVoucher("")
}

// AmountPaidByCard returns the amount in cents collected and kept by card: the
// payments succeeded, minus their refunds.
func (r *Reservation) AmountPaidByCard() int64 {
	var paid int64
	for i := range r.Payments {
		paid += r.Payments[i].NetAmount()
	}
	return paid
}

// AmountPaidByVoucher returns the amount in cents taken from gift vouchers of
// the kind (any kind when empty) and kept: the uses minus what was
// recredited. It requires the GiftVoucher of the uses to be loaded for a kind.
func (r *Reservation) AmountPaidByVoucher(kind string) int64 {
	var paid int64
	for i := range r.GiftVoucherUses {
		if use := &r.GiftVoucherUses[i]; kind == "" || use.GiftVoucher.Kind == kind {
			paid += use.NetAmount()
		}
	}
	return paid
}

// AmountDue returns the amount in cents left to pay: the estimated amount
// minus the amount paid by card and gift voucher, never below zero.
func (r *Reservation) AmountDue() int64 {
	return max(r.EstimatedAmount()-r.AmountPaid(), 0)
}

// EstimatedAmount returns the amount in cents of the reservation, computed from
// the known prices of its participants.
func (r *Reservation) EstimatedAmount() int64 {
	var total int64
	for _, participant := range r.Participants {
		total += toCents(r.Ramble.PriceAmount(participant.PriceLabel))
	}
	return total
}

func toCents(amount float64) int64 {
	return int64(math.Round(amount * 100))
}

// ToModel requires the Ramble (with its prices), Participants, Payments and
// GiftVoucherUses (with their GiftVoucher) to be loaded.
func (r *Reservation) ToModel() *model.Reservation {
	participants := make([]model.Participant, len(r.Participants))
	for i, participant := range r.Participants {
		participants[i] = model.Participant{
			ID:           participant.ID,
			FirstName:    participant.FirstName,
			LastName:     participant.LastName,
			PriceLabel:   participant.PriceLabel,
			PriceAmount:  r.Ramble.PriceAmount(participant.PriceLabel),
			PriceMissing: r.Ramble.PriceMissing(participant.PriceLabel),
			IsBooker:     participant.IsBooker,

			Present:          participant.Present,
			PresenceMarkedAt: participant.PresenceMarkedAt,
			PresenceMarkedBy: participant.PresenceMarkedByID,
		}
	}

	payments := make([]model.ReservationPayment, len(r.Payments))
	for i, payment := range r.Payments {
		payments[i] = model.ReservationPayment{
			ID:           payment.ID,
			CreatedAt:    payment.CreatedAt,
			Amount:       payment.Amount,
			Currency:     payment.Currency,
			Status:       payment.Status,
			PaidAt:       payment.PaidAt,
			RefundedAt:   payment.RefundedAt,
			RefundAmount: payment.RefundAmount,
		}
	}

	uses := make([]model.ReservationGiftVoucherUse, len(r.GiftVoucherUses))
	for i := range r.GiftVoucherUses {
		uses[i] = r.GiftVoucherUses[i].ToModel()
	}

	reservation := &model.Reservation{
		ID:                   r.ID,
		CreatedAt:            r.CreatedAt,
		UpdatedAt:            r.UpdatedAt,
		RambleID:             r.RambleID,
		UserID:               r.UserID,
		ContactEmail:         r.ContactEmail,
		ContactPhone:         r.User.UserProfile.Phone,
		Status:               r.Status,
		ConfirmationDeadline: r.ConfirmationDeadline,
		ConfirmationDate:     r.ConfirmationDate,
		CancellationDate:     r.CancellationDate,
		CancellationReason:   r.CancellationReason,
		Participants:         participants,
		EstimatedAmount:      r.EstimatedAmount(),
		HasMissingPrices:     r.HasMissingPrices(),
		Payments:             payments,
		HasSuccessfulPayment: r.HasSuccessfulPayment(),
		AmountPaid:           r.AmountPaid(),
		AmountDue:            r.AmountDue(),

		GiftVoucherUses:            uses,
		AmountPaidByCard:           r.AmountPaidByCard(),
		AmountPaidByGiftVoucher:    r.AmountPaidByVoucher(GiftVoucherKindPurchased),
		AmountPaidByOfferedVoucher: r.AmountPaidByVoucher(GiftVoucherKindOffered),
	}

	if r.Ramble.ID != 0 {
		reservation.Ramble = &model.ReservationRamble{
			Title:    r.Ramble.Title,
			Date:     r.Ramble.Date,
			Location: r.Ramble.Location,
		}
	}

	return reservation
}

type ReservationFilter struct {
	UserID   *uint
	RambleID *uint
	// RambleIDs restricts to these rambles. A non-nil empty slice matches nothing.
	RambleIDs []uint
	// Email is the exact contact email, whatever its case.
	Email *string
	// Search matches the contact email and the names of the participants.
	Search      *string
	RambleTitle *string
	Status      *string
	Statuses    []string
	// CreatedFrom and CreatedTo bound the creation date, both included.
	CreatedFrom *time.Time
	CreatedTo   *time.Time
	// SortBy is created_at (by default), contact_email or status. SortDesc is
	// true by default: the newest reservations come first.
	SortBy  string
	SortAsc bool
	Limit   *int
	Offset  *int
}

type ReservationRepository interface {
	FindByID(id uint) (*Reservation, error)
	FindAll(filter *ReservationFilter) ([]Reservation, error)
	// CountAll counts the reservations matching the filter, ignoring its pagination.
	CountAll(filter *ReservationFilter) (int64, error)
	// CreateForRamble locks the ramble, hands the ramble as it is once locked
	// (with its prices) and its reservations that are not cancelled to build, and
	// creates the reservation build returns. The lock makes the capacity and
	// uniqueness decisions of build safe from concurrent changes.
	CreateForRamble(rambleID uint, build func(ramble *Ramble, active []Reservation) (*Reservation, error)) (*Reservation, error)
	// ModifyForRamble locks the ramble and runs modify in a transaction with the
	// ramble (and its prices) and its reservations that are not cancelled. The
	// lock makes the capacity decisions of modify safe from concurrent changes.
	ModifyForRamble(rambleID uint, modify func(locked *LockedRamble) error) error
	// FindAwaitingConfirmationRequest returns the pending reservations not yet
	// asked to confirm (without confirmation deadline), whose ramble (not
	// cancelled) takes place after from and up to until.
	FindAwaitingConfirmationRequest(from time.Time, until time.Time) ([]Reservation, error)
	// MarkConfirmationRequested sets the confirmation deadline of the reservation,
	// once its booker has been sent the confirmation request: a reservation with
	// a deadline has been asked to confirm.
	MarkConfirmationRequested(id uint, deadline time.Time) error
	// FindRequestedPendingRambleOnOrBefore returns the pending reservations
	// asked to confirm whose ramble takes place on or before date.
	FindRequestedPendingRambleOnOrBefore(date time.Time) ([]Reservation, error)
	// FindWithOpenPayments returns the reservations, deleted ones included,
	// that have an open payment, without their associations.
	FindWithOpenPayments() ([]Reservation, error)
	// MarkPresence records change on the participant of a reservation of the
	// ramble, unless the presence recorded was changed at the same time or later.
	MarkPresence(rambleID uint, change PresenceChange) (PresenceResult, error)
}

// PresenceChange is a change of the presence of a participant made by a guide or an admin.
type PresenceChange struct {
	ParticipantID uint
	// Present is nil to unmark the participant.
	Present *bool
	// MarkedAt is when the change was made: the latest change wins.
	MarkedAt   time.Time
	MarkedByID uint
}

// PresenceResult tells what became of a presence change.
type PresenceResult struct {
	// Participant is the participant as stored after the change, nil when the
	// ramble has no such participant.
	Participant *Participant
	// ReservationStatus is the status of the participant's reservation.
	ReservationStatus string
	// Applied tells that the change was recorded.
	Applied bool
}

// LockedRamble gives the changes allowed on the reservations of a ramble while it is locked.
type LockedRamble struct {
	tx *gorm.DB

	Ramble *Ramble
	// Active are the ramble's reservations that are not cancelled, by creation date.
	Active []Reservation
}

// Reservation returns the active reservation with the given id, nil when there is none.
func (l *LockedRamble) Reservation(id uint) *Reservation {
	for i := range l.Active {
		if l.Active[i].ID == id {
			return &l.Active[i]
		}
	}
	return nil
}

// CancelledReservation returns the cancelled reservation of the ramble with the
// given id, nil when there is none.
func (l *LockedRamble) CancelledReservation(id uint) (*Reservation, error) {
	var reservation Reservation
	err := l.tx.Preload("Participants", func(db *gorm.DB) *gorm.DB { return db.Order("participants.id ASC") }).
		Preload("Payments").
		Preload("GiftVoucherUses").
		Where("ramble_id = ? AND status = ?", l.Ramble.ID, ReservationStatusCancelled).
		First(&reservation, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &reservation, err
}

// Delete deletes the reservation, and so frees its places.
func (l *LockedRamble) Delete(reservation *Reservation) error {
	if err := l.tx.Delete(&Reservation{}, reservation.ID).Error; err != nil {
		return err
	}
	for i := range l.Active {
		if l.Active[i].ID == reservation.ID {
			l.Active = append(l.Active[:i], l.Active[i+1:]...)
			break
		}
	}
	return nil
}

// AddParticipants saves participants as new participants of reservation.
func (l *LockedRamble) AddParticipants(reservation *Reservation, participants []Participant) error {
	for i := range participants {
		participants[i].ReservationID = reservation.ID
	}
	if err := l.tx.Create(&participants).Error; err != nil {
		return err
	}
	reservation.Participants = append(reservation.Participants, participants...)
	return nil
}

// UpdateParticipant saves the name and price of participant.
func (l *LockedRamble) UpdateParticipant(participant *Participant) error {
	return l.tx.Model(participant).Select("FirstName", "LastName", "PriceLabel").Updates(participant).Error
}

// RemoveParticipant removes the participant from reservation.
func (l *LockedRamble) RemoveParticipant(reservation *Reservation, participantID uint) error {
	if err := l.tx.Where("reservation_id = ?", reservation.ID).Delete(&Participant{}, participantID).Error; err != nil {
		return err
	}
	kept := reservation.Participants[:0]
	for _, participant := range reservation.Participants {
		if participant.ID != participantID {
			kept = append(kept, participant)
		}
	}
	reservation.Participants = kept
	return nil
}

// SaveStatus saves the status of reservation with its confirmation and cancellation details.
func (l *LockedRamble) SaveStatus(reservation *Reservation) error {
	return l.tx.Model(reservation).
		Select("Status", "ConfirmationDate", "CancellationDate", "CancellationReason").
		Updates(reservation).Error
}

type reservationRepository struct {
	db *gorm.DB
}

func NewReservationRepository(db *gorm.DB) ReservationRepository {
	return &reservationRepository{db: db}
}

func preloadReservation(tx *gorm.DB) *gorm.DB {
	return tx.
		Preload("Ramble").
		Preload("Ramble.Prices").
		Preload("User.UserProfile").
		Preload("Participants", func(db *gorm.DB) *gorm.DB { return db.Order("participants.id ASC") }).
		Preload("Payments", func(db *gorm.DB) *gorm.DB { return db.Order("payments.created_at ASC") }).
		Preload("GiftVoucherUses", func(db *gorm.DB) *gorm.DB { return db.Order("gift_voucher_uses.created_at ASC") }).
		Preload("GiftVoucherUses.GiftVoucher")
}

func (r *reservationRepository) FindByID(id uint) (*Reservation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var reservation Reservation
	err := preloadReservation(r.db.WithContext(ctx)).First(&reservation, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}

	return &reservation, nil
}

func applyReservationFilter(tx *gorm.DB, filter *ReservationFilter) *gorm.DB {
	if filter == nil {
		return tx
	}
	if filter.UserID != nil {
		tx = tx.Where("reservations.user_id = ?", *filter.UserID)
	}
	if filter.RambleID != nil {
		tx = tx.Where("reservations.ramble_id = ?", *filter.RambleID)
	}
	if filter.Email != nil {
		tx = tx.Where("LOWER(reservations.contact_email) = LOWER(?)", *filter.Email)
	}
	if filter.Search != nil && *filter.Search != "" {
		term := "%" + *filter.Search + "%"
		tx = tx.Where(`(reservations.contact_email ILIKE ? OR EXISTS (
			SELECT 1 FROM participants
			WHERE participants.reservation_id = reservations.id AND participants.deleted_at IS NULL
			AND (participants.first_name ILIKE ? OR participants.last_name ILIKE ?)))`, term, term, term)
	}
	if filter.RambleTitle != nil && *filter.RambleTitle != "" {
		tx = tx.Where("reservations.ramble_id IN (SELECT id FROM rambles WHERE title ILIKE ?)", "%"+*filter.RambleTitle+"%")
	}
	if filter.Status != nil {
		tx = tx.Where("reservations.status = ?", *filter.Status)
	}
	if len(filter.Statuses) > 0 {
		tx = tx.Where("reservations.status IN ?", filter.Statuses)
	}
	if filter.CreatedFrom != nil {
		tx = tx.Where("reservations.created_at >= ?", *filter.CreatedFrom)
	}
	if filter.CreatedTo != nil {
		tx = tx.Where("reservations.created_at <= ?", *filter.CreatedTo)
	}
	if filter.RambleIDs != nil {
		if len(filter.RambleIDs) == 0 {
			tx = tx.Where("1 = 0")
		} else {
			tx = tx.Where("reservations.ramble_id IN ?", filter.RambleIDs)
		}
	}
	return tx
}

func (r *reservationRepository) FindAll(filter *ReservationFilter) ([]Reservation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tx := applyReservationFilter(r.db.WithContext(ctx).Model(&Reservation{}), filter)
	if filter != nil {
		if filter.Limit != nil {
			tx = tx.Limit(*filter.Limit)
		}
		if filter.Offset != nil {
			tx = tx.Offset(*filter.Offset)
		}
	}

	var reservations []Reservation
	err := preloadReservation(tx).Order(reservationOrder(filter)).Find(&reservations).Error
	return reservations, err
}

// reservationOrder orders by the filter's sort field, then by id to keep pages stable.
func reservationOrder(filter *ReservationFilter) string {
	column, direction := "created_at", "DESC"
	if filter != nil {
		switch filter.SortBy {
		case "contact_email", "status":
			column = filter.SortBy
		}
		if filter.SortAsc {
			direction = "ASC"
		}
	}
	return "reservations." + column + " " + direction + ", reservations.id " + direction
}

func (r *reservationRepository) CountAll(filter *ReservationFilter) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var count int64
	err := applyReservationFilter(r.db.WithContext(ctx).Model(&Reservation{}), filter).Count(&count).Error
	return count, err
}

func (r *reservationRepository) CreateForRamble(rambleID uint, build func(ramble *Ramble, active []Reservation) (*Reservation, error)) (*Reservation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var created *Reservation
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ramble, err := lockRamble(tx, rambleID)
		if err != nil {
			return err
		}

		var active []Reservation
		err = tx.Preload("Participants").
			Where("ramble_id = ? AND status <> ?", rambleID, ReservationStatusCancelled).
			Order("created_at ASC").
			Find(&active).Error
		if err != nil {
			return err
		}

		reservation, err := build(ramble, active)
		if err != nil {
			return err
		}

		if err := tx.Create(reservation).Error; err != nil {
			return err
		}

		created = reservation
		return nil
	})
	if err != nil {
		return nil, err
	}

	return r.FindByID(created.ID)
}

func (r *reservationRepository) ModifyForRamble(rambleID uint, modify func(locked *LockedRamble) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ramble, err := lockRamble(tx, rambleID)
		if err != nil {
			return err
		}

		var active []Reservation
		err = tx.Preload("Participants", func(db *gorm.DB) *gorm.DB { return db.Order("participants.id ASC") }).
			Preload("Payments").
			Preload("GiftVoucherUses").
			Where("ramble_id = ? AND status <> ?", rambleID, ReservationStatusCancelled).
			Order("created_at ASC").
			Find(&active).Error
		if err != nil {
			return err
		}

		return modify(&LockedRamble{tx: tx, Ramble: ramble, Active: active})
	})
}

// lockRamble locks the ramble for the transaction and reads it as it is once
// locked, with its prices, so that the decisions on its places are up to date.
func lockRamble(tx *gorm.DB, rambleID uint) (*Ramble, error) {
	var ramble Ramble
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&ramble, rambleID).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("ramble_id = ?", rambleID).Find(&ramble.Prices).Error; err != nil {
		return nil, err
	}
	return &ramble, nil
}

func (r *reservationRepository) FindAwaitingConfirmationRequest(from time.Time, until time.Time) ([]Reservation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var reservations []Reservation
	err := preloadReservation(r.db.WithContext(ctx)).
		Joins("JOIN rambles ON rambles.id = reservations.ramble_id AND rambles.deleted_at IS NULL").
		Where("reservations.status = ? AND reservations.confirmation_deadline IS NULL", ReservationStatusPending).
		Where("rambles.is_cancelled = ? AND rambles.date > ? AND rambles.date <= ?", false, from, until).
		Order("reservations.created_at ASC").
		Find(&reservations).Error
	return reservations, err
}

func (r *reservationRepository) MarkConfirmationRequested(id uint, deadline time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return r.db.WithContext(ctx).Model(&Reservation{}).
		Where("id = ? AND confirmation_deadline IS NULL", id).
		Update("confirmation_deadline", deadline).Error
}

func (r *reservationRepository) FindWithOpenPayments() ([]Reservation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var reservations []Reservation
	err := r.db.WithContext(ctx).Unscoped().
		Where("EXISTS (SELECT 1 FROM payments WHERE payments.reservation_id = reservations.id AND payments.deleted_at IS NULL AND payments.status IN ?)", OpenPaymentStatuses).
		Order("reservations.created_at ASC").
		Find(&reservations).Error
	return reservations, err
}

func (r *reservationRepository) FindRequestedPendingRambleOnOrBefore(date time.Time) ([]Reservation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var reservations []Reservation
	err := r.db.WithContext(ctx).
		Joins("JOIN rambles ON rambles.id = reservations.ramble_id AND rambles.deleted_at IS NULL").
		Where("reservations.status = ? AND reservations.confirmation_deadline IS NOT NULL AND rambles.date <= ?", ReservationStatusPending, date).
		Order("reservations.created_at ASC").
		Find(&reservations).Error
	return reservations, err
}

func (r *reservationRepository) MarkPresence(rambleID uint, change PresenceChange) (PresenceResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result := PresenceResult{}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		find := func() error {
			var found struct {
				Participant
				ReservationStatus string
			}
			err := tx.Model(&Participant{}).
				Select("participants.*, reservations.status AS reservation_status").
				Joins("JOIN reservations ON reservations.id = participants.reservation_id AND reservations.deleted_at IS NULL").
				Where("participants.id = ? AND reservations.ramble_id = ?", change.ParticipantID, rambleID).
				Take(&found).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				result.Participant = nil
				return nil
			}
			if err != nil {
				return err
			}
			result.Participant = &found.Participant
			result.ReservationStatus = found.ReservationStatus
			return nil
		}

		if err := find(); err != nil || result.Participant == nil || result.ReservationStatus == ReservationStatusCancelled {
			return err
		}

		update := tx.Model(&Participant{}).
			Where("id = ? AND (presence_marked_at IS NULL OR presence_marked_at < ?)", change.ParticipantID, change.MarkedAt).
			Updates(map[string]any{
				"present":               change.Present,
				"presence_marked_at":    change.MarkedAt,
				"presence_marked_by_id": change.MarkedByID,
			})
		if update.Error != nil {
			return update.Error
		}
		result.Applied = update.RowsAffected > 0

		return find()
	})
	return result, err
}
