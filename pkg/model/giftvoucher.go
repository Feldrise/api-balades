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

// Limits of the free text of a purchase, in characters.
const (
	giftVoucherNameMaxLength    = 100
	giftVoucherMessageMaxLength = 500
)

type GiftVoucherPurchasePayload struct {
	BuyerName  string `json:"buyer_name"`
	BuyerEmail string `json:"buyer_email"`
	// Amount in cents: a whole number of euros from 10 € to 300 €.
	Amount          int64   `json:"amount"`
	BeneficiaryName *string `json:"beneficiary_name,omitempty"`
	// Message is the personal message of the buyer, printed on the voucher.
	Message *string `json:"message,omitempty"`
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
