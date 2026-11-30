package dbmodel

import (
	"errors"
	"strings"

	"feldrise.com/balade/pkg/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GiftVoucherUse is an amount taken from a gift voucher to pay a reservation.
// It is final: only the guide of the ramble gives it back, by recrediting it.
type GiftVoucherUse struct {
	gorm.Model

	GiftVoucherID uint        `gorm:"not null;index"`
	GiftVoucher   GiftVoucher `gorm:"foreignKey:GiftVoucherID"`
	ReservationID uint        `gorm:"not null;index"`
	// GuideID is the paying guide of the ramble when the voucher was used: the
	// guide the use is owed to, whoever pays the ramble since.
	GuideID uint  `gorm:"not null;index"`
	Guide   Guide `gorm:"foreignKey:GuideID"`

	Amount int64 `gorm:"not null;check:chk_gift_voucher_uses_amount,amount > 0"` // in cents
	// RecreditedAmount is the part of the amount given back to the voucher so far.
	RecreditedAmount int64 `gorm:"not null;default:0"`
	// Recredits are the parts of the amount given back to the voucher, each
	// dated and settled apart from the use once the use is.
	Recredits []GiftVoucherRecredit `gorm:"foreignKey:GiftVoucherUseID"`

	// PayoutID is the payout that settles the use, nil while it is due.
	PayoutID *uint `gorm:"index"`
}

// GiftVoucherRecredit is a part of a use of a gift voucher given back to the
// voucher. Recredited while its use is due, it lowers what the use is owed and
// is settled with it. Recredited once its use is settled, it is owed back to
// the collector, until a later payout settles it.
type GiftVoucherRecredit struct {
	gorm.Model

	GiftVoucherUseID uint           `gorm:"not null;index"`
	GiftVoucherUse   GiftVoucherUse `gorm:"foreignKey:GiftVoucherUseID"`
	Amount           int64          `gorm:"not null;check:chk_gift_voucher_recredits_amount,amount > 0"` // in cents

	// PayoutID is the payout that settles the recredit, nil while it is not.
	PayoutID *uint `gorm:"index"`
}

// NetAmount returns the amount in cents of the use kept: its amount minus what
// was recredited.
func (u *GiftVoucherUse) NetAmount() int64 {
	return max(u.Amount-u.RecreditedAmount, 0)
}

// MaskedCode returns the normalized code with every character but the last 4
// hidden, in groups of 4 separated by dashes.
func MaskedCode(code string) string {
	const visible, group = 4, 4
	hidden := max(len(code)-visible, 0)
	masked := strings.Repeat("*", hidden) + code[hidden:]

	var groups []string
	for len(masked) > group {
		groups = append(groups, masked[:group])
		masked = masked[group:]
	}
	return strings.Join(append(groups, masked), "-")
}

// ToModel requires the GiftVoucher to be loaded.
func (u *GiftVoucherUse) ToModel() model.ReservationGiftVoucherUse {
	return model.ReservationGiftVoucherUse{
		ID:               u.ID,
		CreatedAt:        u.CreatedAt,
		Code:             MaskedCode(u.GiftVoucher.Code),
		Kind:             u.GiftVoucher.Kind,
		Amount:           u.Amount,
		RecreditedAmount: u.RecreditedAmount,
		NetAmount:        u.NetAmount(),
	}
}

// ErrGiftVoucherBalanceTooLow tells that the balance of the voucher no longer
// covers the use: nothing was recorded.
var ErrGiftVoucherBalanceTooLow = errors.New("the balance of the gift voucher is lower than the use")

// LockGiftVoucher locks the gift voucher of the normalized code for the
// transaction of ForReservation, and returns it as it is once locked, nil when
// none has the code. The reservation is locked first: always in this order.
func (r *paymentRepository) LockGiftVoucher(code string) (*GiftVoucher, error) {
	var voucher GiftVoucher
	err := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("code = ?", code).First(&voucher).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &voucher, nil
}

// RecordGiftVoucherUse records the use and takes its amount from the balance
// of its voucher, in a single statement that never takes the balance below 0.
func (r *paymentRepository) RecordGiftVoucherUse(use *GiftVoucherUse) error {
	taken := r.db.Model(&GiftVoucher{}).
		Where("id = ? AND balance >= ?", use.GiftVoucherID, use.Amount).
		Update("balance", gorm.Expr("balance - ?", use.Amount))
	if taken.Error != nil {
		return taken.Error
	}
	if taken.RowsAffected == 0 {
		return ErrGiftVoucherBalanceTooLow
	}
	return r.db.Omit("GiftVoucher", "Guide", "Recredits").Create(use).Error
}

// ErrRecreditExceedsNetAmount tells that the net amount of the use no longer
// covers the recredit: nothing was recorded.
var ErrRecreditExceedsNetAmount = errors.New("the recredit is greater than the net amount of the use")

// LockGiftVoucherByID locks the gift voucher for the transaction of
// ForReservation, and returns it as it is once locked, nil when none. The
// reservation is locked first: always in this order.
func (r *paymentRepository) LockGiftVoucherByID(id uint) (*GiftVoucher, error) {
	var voucher GiftVoucher
	err := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).First(&voucher, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &voucher, nil
}

// RecreditGiftVoucherUse gives back amount cents of the use to its voucher, in
// statements that never recredit more than the net amount of the use. The
// expiry of the voucher is unchanged.
func (r *paymentRepository) RecreditGiftVoucherUse(use *GiftVoucherUse, amount int64) error {
	recredited := r.db.Model(&GiftVoucherUse{}).
		Where("id = ? AND amount - recredited_amount >= ?", use.ID, amount).
		Update("recredited_amount", gorm.Expr("recredited_amount + ?", amount))
	if recredited.Error != nil {
		return recredited.Error
	}
	if recredited.RowsAffected == 0 {
		return ErrRecreditExceedsNetAmount
	}
	if err := r.db.Omit("GiftVoucherUse").Create(&GiftVoucherRecredit{GiftVoucherUseID: use.ID, Amount: amount}).Error; err != nil {
		return err
	}
	return r.db.Model(&GiftVoucher{}).
		Where("id = ?", use.GiftVoucherID).
		Update("balance", gorm.Expr("balance + ?", amount)).Error
}
