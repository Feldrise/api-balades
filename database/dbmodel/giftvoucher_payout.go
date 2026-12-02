package dbmodel

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GiftVoucherPayout is a transfer, made outside the platform, from the
// collector of gift vouchers to a guide, which settles uses of bought vouchers
// on the rambles of the guide and recredits of uses settled before.
type GiftVoucherPayout struct {
	gorm.Model

	CollectorGuideID uint  `gorm:"not null;index"`
	CollectorGuide   Guide `gorm:"foreignKey:CollectorGuideID"`
	GuideID          uint  `gorm:"not null;index"`
	Guide            Guide `gorm:"foreignKey:GuideID"`

	// PaidOn is the day of the transfer.
	PaidOn time.Time `gorm:"type:date;not null"`
	// Amount in cents of the lines settled, when the payout was recorded.
	Amount int64 `gorm:"not null"`

	// CancelledAt is when the payout was cancelled, its lines due again.
	CancelledAt *time.Time
}

// GiftVoucherPayoutLine is a line a payout settled, for its amount then: a
// use, with its recredits settled with it, or a recredit of a use settled
// before. It stays with its payout once the payout is cancelled, as its
// history; the PayoutID of the use or recredit tells whether it is settled.
type GiftVoucherPayoutLine struct {
	ID uint `gorm:"primaryKey"`

	GiftVoucherPayoutID uint `gorm:"not null;index"`
	// GiftVoucherUseID is the use of the line, the use recredited for a recredit.
	GiftVoucherUseID uint           `gorm:"not null"`
	GiftVoucherUse   GiftVoucherUse `gorm:"foreignKey:GiftVoucherUseID"`
	// GiftVoucherRecreditID is the recredit of the line, nil for a use.
	GiftVoucherRecreditID *uint
	GiftVoucherRecredit   *GiftVoucherRecredit `gorm:"foreignKey:GiftVoucherRecreditID"`
	// Amount in cents settled: the use net of its recredits settled with it,
	// or the recredit, negative.
	Amount int64 `gorm:"not null"`
}

// OwedUseFilter selects the uses of gift vouchers on the rambles of a guide
// other than the collector of the voucher.
type OwedUseFilter struct {
	// Kind is the kind of the vouchers: purchased or offered.
	Kind string
	// CollectorGuideID keeps the vouchers of the collector, every one when nil.
	CollectorGuideID *uint
	// GuideID keeps the uses owed to the guide, every one when nil.
	GuideID *uint
	// Unsettled keeps the uses not settled, or with a recredit not settled.
	Unsettled bool
}

// PayoutFilter selects payouts.
type PayoutFilter struct {
	// CollectorGuideID keeps the payouts of the collector, every one when nil.
	CollectorGuideID *uint
	// GuideID keeps the payouts to the guide, every one when nil.
	GuideID *uint
	// Active keeps the payouts not cancelled.
	Active bool
}

// ErrPayoutLinesChanged tells that lines of a payout were settled meanwhile,
// or no longer exist: nothing was recorded.
var ErrPayoutLinesChanged = errors.New("lines of the payout changed")

// withOwedUse preloads what a line owed of a use shows: its voucher with its
// collector, its guide, and its recredits, oldest first.
func withOwedUse(db *gorm.DB, prefix string) *gorm.DB {
	unscoped := func(db *gorm.DB) *gorm.DB { return db.Unscoped() }
	return db.
		Preload(prefix+"GiftVoucher").
		Preload(prefix+"GiftVoucher.CollectorGuide", unscoped).
		Preload(prefix+"Guide", unscoped).
		Preload(prefix+"Recredits", func(db *gorm.DB) *gorm.DB { return db.Order("gift_voucher_recredits.id ASC") })
}

func (r *giftVoucherRepository) OwedUses(filter OwedUseFilter) ([]GiftVoucherUse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	query := withOwedUse(r.db.WithContext(ctx), "").
		Joins("JOIN gift_vouchers ON gift_vouchers.id = gift_voucher_uses.gift_voucher_id").
		Where("gift_vouchers.kind = ? AND gift_voucher_uses.guide_id <> gift_vouchers.collector_guide_id", filter.Kind).
		Order("gift_voucher_uses.id ASC")
	if filter.CollectorGuideID != nil {
		query = query.Where("gift_vouchers.collector_guide_id = ?", *filter.CollectorGuideID)
	}
	if filter.GuideID != nil {
		query = query.Where("gift_voucher_uses.guide_id = ?", *filter.GuideID)
	}
	if filter.Unsettled {
		query = query.Where(`gift_voucher_uses.payout_id IS NULL OR EXISTS (
			SELECT 1 FROM gift_voucher_recredits
			WHERE gift_voucher_recredits.gift_voucher_use_id = gift_voucher_uses.id
				AND gift_voucher_recredits.payout_id IS NULL AND gift_voucher_recredits.deleted_at IS NULL)`)
	}

	uses := []GiftVoucherUse{}
	err := query.Find(&uses).Error
	return uses, err
}

func (r *giftVoucherRepository) CreatePayout(payout *GiftVoucherPayout, useIDs []uint, recreditIDs []uint, check func(uses []GiftVoucherUse, recredits []GiftVoucherRecredit) ([]GiftVoucherPayoutLine, error)) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The uses are locked, in order, so that no recredit nor other payout
		// changes them meanwhile; a recredit locks its use too.
		lockedIDs := slices.Clone(useIDs)
		if len(recreditIDs) > 0 {
			var recreditUseIDs []uint
			if err := tx.Model(&GiftVoucherRecredit{}).Where("id IN ?", recreditIDs).Pluck("gift_voucher_use_id", &recreditUseIDs).Error; err != nil {
				return err
			}
			lockedIDs = append(lockedIDs, recreditUseIDs...)
		}
		if len(lockedIDs) > 0 {
			var locked []uint
			err := tx.Model(&GiftVoucherUse{}).Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id IN ?", lockedIDs).Order("id ASC").Pluck("id", &locked).Error
			if err != nil {
				return err
			}
		}

		uses := []GiftVoucherUse{}
		if len(useIDs) > 0 {
			if err := withOwedUse(tx, "").Where("id IN ?", useIDs).Find(&uses).Error; err != nil {
				return err
			}
		}
		recredits := []GiftVoucherRecredit{}
		if len(recreditIDs) > 0 {
			if err := withOwedUse(tx.Preload("GiftVoucherUse"), "GiftVoucherUse.").Where("id IN ?", recreditIDs).Find(&recredits).Error; err != nil {
				return err
			}
		}
		if len(uses) != len(useIDs) || len(recredits) != len(recreditIDs) {
			return ErrPayoutLinesChanged
		}

		lines, err := check(uses, recredits)
		if err != nil {
			return err
		}
		payout.Amount = 0
		for _, line := range lines {
			payout.Amount += line.Amount
		}
		if err := tx.Omit("CollectorGuide", "Guide").Create(payout).Error; err != nil {
			return err
		}
		for i := range lines {
			lines[i].GiftVoucherPayoutID = payout.ID
		}
		if len(lines) > 0 {
			if err := tx.Omit("GiftVoucherUse", "GiftVoucherRecredit").Create(&lines).Error; err != nil {
				return err
			}
		}

		if len(useIDs) > 0 {
			settled := tx.Model(&GiftVoucherUse{}).Where("id IN ? AND payout_id IS NULL", useIDs).Update("payout_id", payout.ID)
			if settled.Error != nil {
				return settled.Error
			}
			if settled.RowsAffected != int64(len(useIDs)) {
				return ErrPayoutLinesChanged
			}
			// The recredits of a use due are settled with it.
			err := tx.Model(&GiftVoucherRecredit{}).Where("gift_voucher_use_id IN ? AND payout_id IS NULL", useIDs).Update("payout_id", payout.ID).Error
			if err != nil {
				return err
			}
		}
		if len(recreditIDs) > 0 {
			settled := tx.Model(&GiftVoucherRecredit{}).Where("id IN ? AND payout_id IS NULL", recreditIDs).Update("payout_id", payout.ID)
			if settled.Error != nil {
				return settled.Error
			}
			if settled.RowsAffected != int64(len(recreditIDs)) {
				return ErrPayoutLinesChanged
			}
		}
		return nil
	})
}

func (r *giftVoucherRepository) CancelPayout(id uint, at time.Time) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var cancelled bool
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&GiftVoucherPayout{}).Where("id = ? AND cancelled_at IS NULL", id).Update("cancelled_at", at)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		cancelled = true
		if err := tx.Model(&GiftVoucherUse{}).Where("payout_id = ?", id).Update("payout_id", nil).Error; err != nil {
			return err
		}
		return tx.Model(&GiftVoucherRecredit{}).Where("payout_id = ?", id).Update("payout_id", nil).Error
	})
	return cancelled, err
}

func withPayoutGuides(db *gorm.DB) *gorm.DB {
	unscoped := func(db *gorm.DB) *gorm.DB { return db.Unscoped() }
	return db.Preload("CollectorGuide", unscoped).Preload("Guide", unscoped)
}

func (r *giftVoucherRepository) FindPayout(id uint) (*GiftVoucherPayout, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var payout GiftVoucherPayout
	err := withPayoutGuides(r.db.WithContext(ctx)).First(&payout, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &payout, nil
}

func (r *giftVoucherRepository) ListPayouts(filter PayoutFilter) ([]GiftVoucherPayout, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	query := withPayoutGuides(r.db.WithContext(ctx)).Order("paid_on DESC, id DESC")
	if filter.CollectorGuideID != nil {
		query = query.Where("collector_guide_id = ?", *filter.CollectorGuideID)
	}
	if filter.GuideID != nil {
		query = query.Where("guide_id = ?", *filter.GuideID)
	}
	if filter.Active {
		query = query.Where("cancelled_at IS NULL")
	}
	payouts := []GiftVoucherPayout{}
	err := query.Find(&payouts).Error
	return payouts, err
}

func (r *giftVoucherRepository) PayoutLines(payoutIDs []uint) ([]GiftVoucherPayoutLine, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	lines := []GiftVoucherPayoutLine{}
	if len(payoutIDs) == 0 {
		return lines, nil
	}
	err := withOwedUse(r.db.WithContext(ctx).Preload("GiftVoucherUse").Preload("GiftVoucherRecredit"), "GiftVoucherUse.").
		Where("gift_voucher_payout_id IN ?", payoutIDs).Order("id ASC").Find(&lines).Error
	return lines, err
}
