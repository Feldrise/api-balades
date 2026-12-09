package dbmodel

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Kinds of gift vouchers.
const (
	GiftVoucherKindPurchased = "purchased"
	GiftVoucherKindOffered   = "offered"
)

// Stored statuses of gift vouchers. Expired and exhausted are derived from the
// expiry date and the balance, never stored.
const (
	GiftVoucherStatusActive    = "active"
	GiftVoucherStatusCancelled = "cancelled"
)

// GiftVoucher is an amount in euros, to the bearer, that pays the rambles with
// online payment of any guide until it expires.
type GiftVoucher struct {
	gorm.Model

	// Code is the normalized code: uppercase, without separators.
	Code          string    `gorm:"not null;uniqueIndex"`
	Kind          string    `gorm:"not null"`
	InitialAmount int64     `gorm:"not null"` // in cents
	Balance       int64     `gorm:"not null;check:chk_gift_vouchers_balance,balance >= 0"`
	IssuedAt      time.Time `gorm:"not null"`
	ExpiresAt     time.Time `gorm:"not null"`

	Status             string `gorm:"not null;default:'active'"`
	CancelledAt        *time.Time
	CancellationReason *string

	// CollectorGuideID is the collector who sold or offered the voucher: the
	// debts of its uses stay his, whoever the collector is now.
	CollectorGuideID uint  `gorm:"not null;index"`
	CollectorGuide   Guide `gorm:"foreignKey:CollectorGuideID"`

	// A purchased voucher: its buyer and the payment of its purchase, which
	// issues a single voucher.
	BuyerName  *string
	BuyerEmail *string `gorm:"index"`
	PaymentID  *uint   `gorm:"uniqueIndex"`

	// An offered voucher: who it is sent to, and why.
	RecipientEmail *string
	InternalReason *string

	BeneficiaryName *string
	Message         *string

	// EmailSentAt is when the email with the code was sent, nil until then.
	EmailSentAt *time.Time

	// Uses are the amounts taken from the voucher.
	Uses []GiftVoucherUse `gorm:"foreignKey:GiftVoucherID"`
}

// GiftVoucherPurchase is what the buyer of a gift voucher chose, kept with the
// payment of the purchase until it is paid and the voucher issued.
type GiftVoucherPurchase struct {
	gorm.Model

	PaymentID       uint    `gorm:"not null;uniqueIndex"`
	Payment         Payment `gorm:"foreignKey:PaymentID"`
	BeneficiaryName *string
	Message         *string
	// Newsletter tells that the buyer asked to be subscribed to the newsletter
	// once the voucher is paid.
	Newsletter bool `gorm:"not null;default:false"`
}

// GiftVoucherSetting holds, in a single row, the settings of the gift vouchers.
type GiftVoucherSetting struct {
	ID        uint `gorm:"primaryKey"`
	UpdatedAt time.Time

	// CollectorGuideID is the guide who collects the sales of gift vouchers,
	// nil when none is designated.
	CollectorGuideID *uint
	CollectorGuide   *Guide `gorm:"foreignKey:CollectorGuideID"`
}

const giftVoucherSettingID = 1

type GiftVoucherRepository interface {
	// Collector returns the guide designated to collect the sales of gift
	// vouchers, nil when none is.
	Collector() (*Guide, error)
	// SetCollector designates the guide as the collector, or none when nil.
	SetCollector(guideID *uint) error
	// CreatePurchase records the payment of a purchase with what the buyer
	// chose, both or neither.
	CreatePurchase(payment *Payment, purchase *GiftVoucherPurchase) error
	// IssueForPayment issues, once whatever how often it is called, the voucher
	// bought by the payment, built by issue with the payment locked, unless
	// issue returns nil. It returns the voucher, issued now or before, or nil
	// when the payment is not the purchase of a voucher or none was issued.
	IssueForPayment(paymentID uint, issue func(payment *Payment, purchase *GiftVoucherPurchase) (*GiftVoucher, error)) (*GiftVoucher, error)
	// SendEmailOnce runs send with the voucher locked unless its email was
	// sent, and records it sent when send succeeds.
	SendEmailOnce(voucherID uint, at time.Time, send func(voucher *GiftVoucher) error) error
	// FindByCode returns the voucher of the normalized code, nil when none.
	FindByCode(code string) (*GiftVoucher, error)

	// Create records the voucher, offered.
	Create(voucher *GiftVoucher) error
	// CollectedBy tells whether the guide collected any voucher.
	CollectedBy(guideID uint) (bool, error)
	// FindByID returns the voucher with its Uses and their Guide, nil when none.
	FindByID(id uint) (*GiftVoucher, error)
	// List returns the vouchers of the filter, newest first, with their Uses
	// and their Guide.
	List(filter GiftVoucherFilter) ([]GiftVoucher, error)
	// UseReservations returns the reservation and ramble of each use, by
	// reservation ID, deleted ones included.
	UseReservations(uses []GiftVoucherUse) (map[uint]UseReservation, error)
	// Cancel cancels the voucher, its balance going to 0, unless it is
	// cancelled already. It reports whether it cancelled it.
	Cancel(id uint, at time.Time, reason string) (bool, error)
	// CancelForPayment cancels, as Cancel does, the voucher bought by the
	// payment, if any.
	CancelForPayment(paymentID uint, at time.Time, reason string) (bool, error)

	// OwedUses returns the uses of the filter, oldest first, with their
	// GiftVoucher and its CollectorGuide, their Guide and their Recredits.
	OwedUses(filter OwedUseFilter) ([]GiftVoucherUse, error)
	// CreatePayout records the payout settling the uses, with their recredits
	// not settled yet, and the recredits, all locked as check sees them, with
	// the lines check returns, unless it fails. The amount of the payout is
	// the sum of its lines.
	CreatePayout(payout *GiftVoucherPayout, useIDs []uint, recreditIDs []uint, check func(uses []GiftVoucherUse, recredits []GiftVoucherRecredit) ([]GiftVoucherPayoutLine, error)) error
	// CancelPayout cancels the payout, its uses and recredits due again,
	// unless it is cancelled already. It reports whether it cancelled it.
	CancelPayout(id uint, at time.Time) (bool, error)
	// FindPayout returns the payout with its guides, nil when none.
	FindPayout(id uint) (*GiftVoucherPayout, error)
	// ListPayouts returns the payouts of the filter, latest first, with their guides.
	ListPayouts(filter PayoutFilter) ([]GiftVoucherPayout, error)
	// PayoutLines returns the lines the payouts settled, cancelled or not,
	// with their GiftVoucherUse as OwedUses returns it and their
	// GiftVoucherRecredit.
	PayoutLines(payoutIDs []uint) ([]GiftVoucherPayoutLine, error)
}

type giftVoucherRepository struct {
	db *gorm.DB
}

func NewGiftVoucherRepository(db *gorm.DB) GiftVoucherRepository {
	return &giftVoucherRepository{db: db}
}

func (r *giftVoucherRepository) Collector() (*Guide, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var setting GiftVoucherSetting
	err := r.db.WithContext(ctx).Preload("CollectorGuide").First(&setting, giftVoucherSettingID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return setting.CollectorGuide, nil
}

func (r *giftVoucherRepository) SetCollector(guideID *uint) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"collector_guide_id", "updated_at"}),
	}).Create(&GiftVoucherSetting{ID: giftVoucherSettingID, CollectorGuideID: guideID}).Error
}

func (r *giftVoucherRepository) CreatePurchase(payment *Payment, purchase *GiftVoucherPurchase) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(payment).Error; err != nil {
			return err
		}
		purchase.PaymentID = payment.ID
		return tx.Omit("Payment").Create(purchase).Error
	})
}

func (r *giftVoucherRepository) IssueForPayment(paymentID uint, issue func(payment *Payment, purchase *GiftVoucherPurchase) (*GiftVoucher, error)) (*GiftVoucher, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// The payment of a reservation is never locked.
	var purchase GiftVoucherPurchase
	err := r.db.WithContext(ctx).Where("payment_id = ?", paymentID).First(&purchase).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var issued *GiftVoucher
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var payment Payment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&payment, paymentID).Error; err != nil {
			return err
		}

		var existing GiftVoucher
		err := tx.Where("payment_id = ?", paymentID).First(&existing).Error
		if err == nil {
			issued = &existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		voucher, err := issue(&payment, &purchase)
		if err != nil || voucher == nil {
			return err
		}
		voucher.PaymentID = &payment.ID
		if err := tx.Omit("CollectorGuide").Create(voucher).Error; err != nil {
			return err
		}
		issued = voucher
		return nil
	})
	return issued, err
}

func (r *giftVoucherRepository) SendEmailOnce(voucherID uint, at time.Time, send func(voucher *GiftVoucher) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var voucher GiftVoucher
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&voucher, voucherID).Error; err != nil {
			return err
		}
		if voucher.EmailSentAt != nil {
			return nil
		}
		if err := send(&voucher); err != nil {
			return err
		}
		return tx.Model(&GiftVoucher{}).Where("id = ?", voucherID).Update("email_sent_at", at).Error
	})
}

func (r *giftVoucherRepository) FindByCode(code string) (*GiftVoucher, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var voucher GiftVoucher
	err := r.db.WithContext(ctx).Where("code = ?", code).First(&voucher).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &voucher, nil
}

// Statuses of gift vouchers derived at a given time.
const (
	GiftVoucherStatusExpired   = "expired"
	GiftVoucherStatusExhausted = "exhausted"
)

// StatusAt returns the status of the voucher at the given time: cancelled,
// expired, exhausted (no balance left) or active.
func (v *GiftVoucher) StatusAt(now time.Time) string {
	switch {
	case v.Status == GiftVoucherStatusCancelled:
		return GiftVoucherStatusCancelled
	case !now.Before(v.ExpiresAt):
		return GiftVoucherStatusExpired
	case v.Balance <= 0:
		return GiftVoucherStatusExhausted
	}
	return GiftVoucherStatusActive
}
