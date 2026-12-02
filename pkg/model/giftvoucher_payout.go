package model

import (
	"errors"
	"net/http"
	"time"
)

// Kinds of the lines of what a collector owes a guide.
const (
	// GiftVoucherDebtLineUse is a use of a gift voucher on a ramble of the guide.
	GiftVoucherDebtLineUse = "use"
	// GiftVoucherDebtLineAdjustment is a recredit of a use already settled, owed back to the collector.
	GiftVoucherDebtLineAdjustment = "adjustment"
)

// GiftVoucherDebtLine is a line of what a collector owes a guide.
type GiftVoucherDebtLine struct {
	// Kind is use, or adjustment: a recredit of a use already settled by a payout, of a negative amount.
	Kind string `json:"kind"`
	// ID is the ID of the use, or of the recredit of an adjustment, to settle by a payout.
	ID uint `json:"id"`
	// UseID is the use of the line.
	UseID uint `json:"use_id"`
	// CreatedAt is when the voucher was used, or the use recredited.
	CreatedAt time.Time `json:"created_at"`
	// Code of the voucher, in groups separated by dashes: hidden but its last 4 characters, e.g. ****-****-****-PQRS, to the guide owed.
	Code          string     `json:"code"`
	ReservationID uint       `json:"reservation_id"`
	RambleID      uint       `json:"ramble_id"`
	RambleTitle   string     `json:"ramble_title"`
	RambleDate    *time.Time `json:"ramble_date"`
	// Amount in cents owed to the guide: the net amount of a use, negative for an adjustment.
	Amount int64 `json:"amount"`
} // @name GiftVoucherDebtLine

// GiftVoucherGuideBalance is what a collector owes a guide for the gift
// vouchers he collected, or what offered vouchers paid the guide.
type GiftVoucherGuideBalance struct {
	CollectorGuideID uint   `json:"collector_guide_id"`
	CollectorName    string `json:"collector_name"`
	GuideID          uint   `json:"guide_id"`
	GuideName        string `json:"guide_name"`
	// Total in cents of the lines, negative when recredits of uses settled outweigh the uses due.
	Total int64                 `json:"total"`
	Lines []GiftVoucherDebtLine `json:"lines"`
} // @name GiftVoucherGuideBalance

// GiftVoucherDebts is what collectors owe the guides.
type GiftVoucherDebts struct {
	// Debts are what each collector owes each guide for the uses of bought vouchers on his rambles, not settled yet.
	Debts []GiftVoucherGuideBalance `json:"debts"`
	// Offered are the uses of offered vouchers on the rambles of other guides: never owed, apart from the debts.
	Offered []GiftVoucherGuideBalance `json:"offered"`
} // @name GiftVoucherDebts

// GiftVoucherPayout is a transfer, made outside the platform, from a
// collector to a guide, which settles lines of what he owed him.
type GiftVoucherPayout struct {
	ID               uint      `json:"id"`
	CreatedAt        time.Time `json:"created_at"`
	CollectorGuideID uint      `json:"collector_guide_id"`
	CollectorName    string    `json:"collector_name"`
	GuideID          uint      `json:"guide_id"`
	GuideName        string    `json:"guide_name"`
	// PaidOn is the day of the transfer, as YYYY-MM-DD.
	PaidOn string `json:"paid_on"`
	// Amount in cents of the lines settled.
	Amount      int64      `json:"amount"`
	CancelledAt *time.Time `json:"cancelled_at"`
	// Lines are the lines the payout settled, with their amount when it was recorded, kept once it is cancelled.
	Lines []GiftVoucherDebtLine `json:"lines"`
} // @name GiftVoucherPayout

// GiftVoucherOwed is what a guide is owed for the gift vouchers used on his rambles.
type GiftVoucherOwed struct {
	// Due is what each collector owes the guide, not settled yet.
	Due []GiftVoucherGuideBalance `json:"due"`
	// Payouts are the payouts made to the guide, not cancelled, latest first.
	Payouts []GiftVoucherPayout `json:"payouts"`
	// Offered are the uses of offered vouchers on the rambles of the guide, never owed.
	Offered []GiftVoucherGuideBalance `json:"offered"`
} // @name GiftVoucherOwed

type GiftVoucherPayoutPayload struct {
	// CollectorGuideID is the collector who pays out: the user himself when omitted, required for an admin.
	CollectorGuideID *uint `json:"collector_guide_id,omitempty"`
	// GuideID is the guide paid.
	GuideID uint `json:"guide_id"`
	// PaidOn is the day of the transfer, as YYYY-MM-DD.
	PaidOn string `json:"paid_on"`
	// UseIDs and AdjustmentIDs are the IDs of the lines settled, of kind use and adjustment. When both are omitted, every line owed to the guide is settled.
	UseIDs        []uint `json:"use_ids,omitempty"`
	AdjustmentIDs []uint `json:"adjustment_ids,omitempty"`

	// Day is PaidOn parsed.
	Day time.Time `json:"-" swaggerignore:"true"`
} // @name GiftVoucherPayoutPayload

func (p *GiftVoucherPayoutPayload) Bind(r *http.Request) error {
	if p.GuideID == 0 {
		return errors.New("guide_id is required")
	}
	day, err := time.Parse(time.DateOnly, p.PaidOn)
	if err != nil {
		return errors.New("paid_on must be a day, as YYYY-MM-DD")
	}
	p.Day = day
	if p.UseIDs != nil && p.AdjustmentIDs != nil && len(p.UseIDs) == 0 && len(p.AdjustmentIDs) == 0 {
		return errors.New("a payout settles at least one line")
	}
	return nil
}
