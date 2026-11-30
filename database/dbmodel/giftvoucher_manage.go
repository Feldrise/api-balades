package dbmodel

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// GiftVoucherFilter selects the vouchers a collector sees.
type GiftVoucherFilter struct {
	// CollectorGuideID keeps the vouchers of the collector, every voucher when nil.
	CollectorGuideID *uint
	// Search keeps the vouchers whose normalized code, buyer email or recipient
	// email contains it, ignoring case.
	Search string
	// Status keeps the vouchers of the status at Now: active, expired,
	// exhausted or cancelled.
	Status string
	// Kind keeps the vouchers of the kind: purchased or offered.
	Kind string
	// Now is when the status is derived.
	Now time.Time
}

// UseReservation is the reservation a gift voucher paid, with its ramble.
type UseReservation struct {
	ReservationID uint
	RambleID      uint
	RambleTitle   string
	RambleDate    *time.Time
}

func (r *giftVoucherRepository) Create(voucher *GiftVoucher) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return r.db.WithContext(ctx).Omit("CollectorGuide", "Uses").Create(voucher).Error
}

func (r *giftVoucherRepository) CollectedBy(guideID uint) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var count int64
	err := r.db.WithContext(ctx).Model(&GiftVoucher{}).Where("collector_guide_id = ?", guideID).Limit(1).Count(&count).Error
	return count > 0, err
}

// withUses preloads the uses of the vouchers, oldest first, with their guide.
func withUses(db *gorm.DB) *gorm.DB {
	return db.
		Preload("Uses", func(db *gorm.DB) *gorm.DB { return db.Order("gift_voucher_uses.created_at ASC") }).
		Preload("Uses.Guide", func(db *gorm.DB) *gorm.DB { return db.Unscoped() })
}

func (r *giftVoucherRepository) FindByID(id uint) (*GiftVoucher, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var voucher GiftVoucher
	err := withUses(r.db.WithContext(ctx)).First(&voucher, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &voucher, nil
}

func (r *giftVoucherRepository) List(filter GiftVoucherFilter) ([]GiftVoucher, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	query := withUses(r.db.WithContext(ctx)).Order("issued_at DESC, id DESC")
	if filter.CollectorGuideID != nil {
		query = query.Where("collector_guide_id = ?", *filter.CollectorGuideID)
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		pattern := "%" + escapeLike(strings.ToLower(search)) + "%"
		code := "%" + escapeLike(strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(search))) + "%"
		query = query.Where("code LIKE ? OR LOWER(buyer_email) LIKE ? OR LOWER(recipient_email) LIKE ?", code, pattern, pattern)
	}
	if filter.Kind != "" {
		query = query.Where("kind = ?", filter.Kind)
	}
	switch filter.Status {
	case "":
	case GiftVoucherStatusCancelled:
		query = query.Where("status = ?", GiftVoucherStatusCancelled)
	case GiftVoucherStatusExpired:
		query = query.Where("status = ? AND expires_at <= ?", GiftVoucherStatusActive, filter.Now)
	case GiftVoucherStatusExhausted:
		query = query.Where("status = ? AND expires_at > ? AND balance <= 0", GiftVoucherStatusActive, filter.Now)
	case GiftVoucherStatusActive:
		query = query.Where("status = ? AND expires_at > ? AND balance > 0", GiftVoucherStatusActive, filter.Now)
	default:
		return []GiftVoucher{}, nil
	}

	vouchers := []GiftVoucher{}
	err := query.Find(&vouchers).Error
	return vouchers, err
}

// escapeLike escapes the wildcards of a LIKE pattern.
func escapeLike(text string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text)
}

func (r *giftVoucherRepository) UseReservations(uses []GiftVoucherUse) (map[uint]UseReservation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result := map[uint]UseReservation{}
	if len(uses) == 0 {
		return result, nil
	}
	ids := make([]uint, len(uses))
	for i := range uses {
		ids[i] = uses[i].ReservationID
	}

	var rows []UseReservation
	err := r.db.WithContext(ctx).Table("reservations").
		Select("reservations.id AS reservation_id, rambles.id AS ramble_id, rambles.title AS ramble_title, rambles.date AS ramble_date").
		Joins("JOIN rambles ON rambles.id = reservations.ramble_id").
		Where("reservations.id IN ?", ids).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ReservationID] = row
	}
	return result, nil
}

// cancellation is the change cancelling a voucher.
func cancellation(at time.Time, reason string) map[string]any {
	return map[string]any{
		"status":              GiftVoucherStatusCancelled,
		"balance":             0,
		"cancelled_at":        at,
		"cancellation_reason": reason,
	}
}

func (r *giftVoucherRepository) Cancel(id uint, at time.Time, reason string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result := r.db.WithContext(ctx).Model(&GiftVoucher{}).
		Where("id = ? AND status <> ?", id, GiftVoucherStatusCancelled).
		Updates(cancellation(at, reason))
	return result.RowsAffected > 0, result.Error
}

func (r *giftVoucherRepository) CancelForPayment(paymentID uint, at time.Time, reason string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result := r.db.WithContext(ctx).Model(&GiftVoucher{}).
		Where("payment_id = ? AND status <> ?", paymentID, GiftVoucherStatusCancelled).
		Updates(cancellation(at, reason))
	return result.RowsAffected > 0, result.Error
}
