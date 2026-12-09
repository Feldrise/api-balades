package model

import (
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

type GiftVoucherCollector struct {
	// GuideID is the guide who collects the sales of gift vouchers, null when none is designated.
	GuideID *uint `json:"guide_id"`
} // @name GiftVoucherCollector

type GiftVoucherAvailability struct {
	// Available tells whether gift vouchers can be bought: a collector with online payment is designated.
	Available bool `json:"available"`
} // @name GiftVoucherAvailability

// Limits of the free text printed on a voucher, in characters, for the
// voucher to fit its single page.
const (
	giftVoucherNameMaxLength    = 60
	giftVoucherMessageMaxLength = 300
)

type GiftVoucherPurchasePayload struct {
	// BuyerName is printed on the voucher, up to 60 characters.
	BuyerName  string `json:"buyer_name"`
	BuyerEmail string `json:"buyer_email"`
	// Amount in cents: a whole number of euros from 10 € to 300 €.
	Amount int64 `json:"amount"`
	// BeneficiaryName is printed on the voucher, up to 60 characters.
	BeneficiaryName *string `json:"beneficiary_name,omitempty"`
	// Message is the personal message of the buyer, printed on the voucher, up to 300 characters.
	Message *string `json:"message,omitempty"`
	// Newsletter subscribes the buyer to the newsletter once the payment succeeds, false by default.
	Newsletter bool `json:"newsletter,omitempty"`
} // @name GiftVoucherPurchasePayload

func (p *GiftVoucherPurchasePayload) Bind(r *http.Request) error {
	p.BuyerName = strings.TrimSpace(p.BuyerName)
	p.BuyerEmail = strings.TrimSpace(p.BuyerEmail)
	p.BeneficiaryName = trimmedOrNil(p.BeneficiaryName)
	p.Message = trimmedOrNil(p.Message)

	switch {
	case p.BuyerName == "":
		return errors.New("buyer_name is required")
	case utf8.RuneCountInString(p.BuyerName) > giftVoucherNameMaxLength:
		return fmt.Errorf("buyer_name is limited to %d characters", giftVoucherNameMaxLength)
	case p.BuyerEmail == "":
		return errors.New("buyer_email is required")
	case !isEmail(p.BuyerEmail):
		return errors.New("buyer_email is not a valid email")
	case p.BeneficiaryName != nil && utf8.RuneCountInString(*p.BeneficiaryName) > giftVoucherNameMaxLength:
		return fmt.Errorf("beneficiary_name is limited to %d characters", giftVoucherNameMaxLength)
	case p.Message != nil && utf8.RuneCountInString(*p.Message) > giftVoucherMessageMaxLength:
		return fmt.Errorf("message is limited to %d characters", giftVoucherMessageMaxLength)
	}
	return nil
}

// trimmedOrNil returns the text trimmed, nil when empty.
func trimmedOrNil(text *string) *string {
	if text == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*text)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// isEmail tells whether address is a bare email address.
func isEmail(address string) bool {
	parsed, err := mail.ParseAddress(address)
	return err == nil && parsed.Address == address && len(address) <= 254
}

type GiftVoucherLookupPayload struct {
	// Code as typed: its case, spaces and dashes do not matter.
	Code string `json:"code"`
} // @name GiftVoucherLookupPayload

func (p *GiftVoucherLookupPayload) Bind(r *http.Request) error {
	if strings.TrimSpace(p.Code) == "" {
		return errors.New("code is required")
	}
	return nil
}

// GiftVoucherBalance is what anyone with its code learns of a gift voucher.
type GiftVoucherBalance struct {
	// Code in groups separated by dashes.
	Code          string    `json:"code"`
	InitialAmount int64     `json:"initial_amount"` // in cents
	Balance       int64     `json:"balance"`        // in cents
	ExpiresAt     time.Time `json:"expires_at"`
	// Status is active, expired, exhausted (no balance left) or cancelled.
	Status string `json:"status"`
} // @name GiftVoucherBalance

type GiftVoucherUsePayload struct {
	// Code as typed: its case, spaces and dashes do not matter.
	Code string `json:"code"`
} // @name GiftVoucherUsePayload

func (p *GiftVoucherUsePayload) Bind(r *http.Request) error {
	if strings.TrimSpace(p.Code) == "" {
		return errors.New("code is required")
	}
	return nil
}

// GiftVoucherUse is what a gift voucher pays, or would pay, of a reservation.
type GiftVoucherUse struct {
	// Code in groups separated by dashes.
	Code string `json:"code"`
	// Amount in cents taken from the voucher: the least of its balance and the amount due.
	Amount int64 `json:"amount"`
	// VoucherBalance is the balance in cents left on the voucher after the use.
	VoucherBalance int64 `json:"voucher_balance"`
	// AmountDue is the amount in cents the reservation still owes after the use, to pay by card.
	AmountDue int64 `json:"amount_due"`
} // @name GiftVoucherUse

// ReservationPaidByGiftVoucher is the reservation once a gift voucher paid
// part of it, with the payment by card of the rest, if any.
type ReservationPaidByGiftVoucher struct {
	*ReservationWithPayment
	GiftVoucherUse GiftVoucherUse `json:"gift_voucher_use"`
} // @name ReservationPaidByGiftVoucher

// Limit of the internal reason of an offered voucher, and of the reason of a
// cancellation, in characters.
const giftVoucherReasonMaxLength = 500

type GiftVoucherOfferPayload struct {
	// Amount in cents, of at least 1 cent, without limit.
	Amount int64 `json:"amount"`
	// RecipientEmail is who the voucher is emailed to.
	RecipientEmail string `json:"recipient_email"`
	// BeneficiaryName is printed on the voucher, up to 60 characters.
	BeneficiaryName *string `json:"beneficiary_name,omitempty"`
	// Message is printed on the voucher, up to 300 characters.
	Message *string `json:"message,omitempty"`
	// InternalReason tells why the voucher is offered, never shown to its recipient.
	InternalReason *string `json:"internal_reason,omitempty"`
} // @name GiftVoucherOfferPayload

func (p *GiftVoucherOfferPayload) Bind(r *http.Request) error {
	p.RecipientEmail = strings.TrimSpace(p.RecipientEmail)
	p.BeneficiaryName = trimmedOrNil(p.BeneficiaryName)
	p.Message = trimmedOrNil(p.Message)
	p.InternalReason = trimmedOrNil(p.InternalReason)

	switch {
	case p.Amount < 1:
		return errors.New("amount must be of at least 1 cent")
	case p.RecipientEmail == "":
		return errors.New("recipient_email is required")
	case !isEmail(p.RecipientEmail):
		return errors.New("recipient_email is not a valid email")
	case p.BeneficiaryName != nil && utf8.RuneCountInString(*p.BeneficiaryName) > giftVoucherNameMaxLength:
		return fmt.Errorf("beneficiary_name is limited to %d characters", giftVoucherNameMaxLength)
	case p.Message != nil && utf8.RuneCountInString(*p.Message) > giftVoucherMessageMaxLength:
		return fmt.Errorf("message is limited to %d characters", giftVoucherMessageMaxLength)
	case p.InternalReason != nil && utf8.RuneCountInString(*p.InternalReason) > giftVoucherReasonMaxLength:
		return fmt.Errorf("internal_reason is limited to %d characters", giftVoucherReasonMaxLength)
	}
	return nil
}

type GiftVoucherCancelPayload struct {
	// Reason tells why the voucher is cancelled.
	Reason string `json:"reason"`
} // @name GiftVoucherCancelPayload

func (p *GiftVoucherCancelPayload) Bind(r *http.Request) error {
	p.Reason = strings.TrimSpace(p.Reason)
	switch {
	case p.Reason == "":
		return errors.New("reason is required")
	case utf8.RuneCountInString(p.Reason) > giftVoucherReasonMaxLength:
		return fmt.Errorf("reason is limited to %d characters", giftVoucherReasonMaxLength)
	}
	return nil
}

// GiftVoucherAccess tells what the user can do with the gift vouchers.
type GiftVoucherAccess struct {
	// Manage tells whether the user sees and cancels gift vouchers: an admin
	// allowed to manage payments sees them all, a collector, current or former,
	// those he collected.
	Manage bool `json:"manage"`
	// Offer tells whether the user offers gift vouchers: an admin allowed to
	// manage payments, or the current collector.
	Offer bool `json:"offer"`
} // @name GiftVoucherAccess

// GiftVoucher is a gift voucher as its collector sees it.
type GiftVoucher struct {
	ID uint `json:"id"`
	// Code in groups separated by dashes.
	Code string `json:"code"`
	// Kind is purchased or offered.
	Kind          string    `json:"kind"`
	InitialAmount int64     `json:"initial_amount"` // in cents
	Balance       int64     `json:"balance"`        // in cents
	IssuedAt      time.Time `json:"issued_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	// Status is active, expired, exhausted (no balance left) or cancelled.
	Status             string     `json:"status"`
	CancelledAt        *time.Time `json:"cancelled_at"`
	CancellationReason *string    `json:"cancellation_reason"`
	// CollectorGuideID is the collector who sold or offered the voucher.
	CollectorGuideID uint `json:"collector_guide_id"`
	// BuyerName and BuyerEmail are those of the buyer of a purchased voucher.
	BuyerName  *string `json:"buyer_name"`
	BuyerEmail *string `json:"buyer_email"`
	// RecipientEmail and InternalReason are those of an offered voucher.
	RecipientEmail  *string `json:"recipient_email"`
	InternalReason  *string `json:"internal_reason"`
	BeneficiaryName *string `json:"beneficiary_name"`
	Message         *string `json:"message"`
	// Uses are the amounts taken from the voucher, oldest first.
	Uses []GiftVoucherUseDetail `json:"uses"`
} // @name GiftVoucher

// GiftVoucherUseDetail is an amount taken from a gift voucher, as its
// collector sees it.
type GiftVoucherUseDetail struct {
	ID            uint       `json:"id"`
	CreatedAt     time.Time  `json:"created_at"`
	ReservationID uint       `json:"reservation_id"`
	RambleID      uint       `json:"ramble_id"`
	RambleTitle   string     `json:"ramble_title"`
	RambleDate    *time.Time `json:"ramble_date"`
	// GuideID is the paying guide of the ramble when the voucher was used, the guide the use is owed to.
	GuideID          uint   `json:"guide_id"`
	GuideName        string `json:"guide_name"`
	Amount           int64  `json:"amount"`            // in cents
	RecreditedAmount int64  `json:"recredited_amount"` // in cents
	NetAmount        int64  `json:"net_amount"`        // in cents
} // @name GiftVoucherUseDetail

type GiftVoucherRecreditPayload struct {
	// Amount in cents given back to the voucher, of at least 1 cent, within the net amount of the use.
	Amount int64 `json:"amount"`
} // @name GiftVoucherRecreditPayload

func (p *GiftVoucherRecreditPayload) Bind(r *http.Request) error {
	if p.Amount < 1 {
		return errors.New("amount must be of at least 1 cent")
	}
	return nil
}
