package email

//go:generate mockgen -source=types.go -destination=../../mocks/mock_emailservice.go -package=mocks

// Templates

type AuthenticationData struct {
	Code string
}

type ReservationConfirmationData struct {
	Title    string
	Date     string
	Location string
	// Status is pending, confirmed, waiting_list or cancelled.
	Status string
	// Change is empty for a new reservation, or participants_added,
	// participants_removed, promoted (left the waiting list) or status_updated
	// (set by an admin).
	Change       string
	Participants []ReservationParticipantInfo
	// HasPrices tells whether the ramble has prices, so an estimated amount.
	HasPrices bool
	// EstimatedAmount is formatted, e.g. "18,50 €", and sums the known prices.
	EstimatedAmount string
	// HasMissingPrices tells that a participant's price is unknown.
	HasMissingPrices bool
	PaymentEnabled   bool
	ReservationURL   string
}

type ReservationParticipantInfo struct {
	Name       string
	PriceLabel string
	// Price is formatted, e.g. "12,50 €".
	Price string
	// PriceMissing tells that the ramble has prices but the participant's is unknown.
	PriceMissing bool
}

type EventConfirmationRequestData struct {
	FirstName            string
	LastName             string
	Title                string
	Date                 string
	Location             string
	ConfirmationDeadline string
	// ConfirmationURL is the page of the app where the booker confirms the reservation.
	ConfirmationURL string
	// HasMissingPrices tells that a participant's price is unknown, so that it
	// must be specified before confirming.
	HasMissingPrices bool
}

type RambleCancellationData struct {
	FirstName          string
	LastName           string
	Title              string
	Date               string
	Location           string
	CancellationReason string
}

// PaymentConfirmationData is the email telling the booker that the
// reservation is paid, by card and gift vouchers. Amounts are formatted, e.g.
// "18,50 €".
type PaymentConfirmationData struct {
	Title    string
	Date     string
	Location string
	// Amount is the amount of the reservation, all paid.
	Amount string
	// PaidByCard is the part paid by card, empty when none.
	PaidByCard string
	// GiftVoucherUses are the parts paid by gift vouchers.
	GiftVoucherUses []GiftVoucherUseInfo
	ReservationURL  string
}

type GiftVoucherUseInfo struct {
	// Kind is « Bon cadeau » or « Bon offert ».
	Kind string
	// Code is hidden but its last 4 characters.
	Code   string
	Amount string
}

// GiftVoucherData is the email of a gift voucher, with its code. Its free
// texts are written by the buyer: the template escapes them.
type GiftVoucherData struct {
	// Offered tells that the voucher is offered by the collector, emailed to
	// its recipient rather than to a buyer.
	Offered         bool
	BuyerName       string
	BeneficiaryName string
	Message         string
	// Amount is formatted, e.g. "50,00 €".
	Amount string
	// Code is displayed in groups separated by dashes.
	Code string
	// ExpiresAt is formatted, e.g. "15 juin 2030".
	ExpiresAt string
	// BalanceURL is the page where the balance of the voucher is looked up.
	BalanceURL string
	// NewsletterURL is where one subscribes to the newsletter announcing the rambles.
	NewsletterURL string
}

// Service

type Credentials struct {
	Host     string
	Port     int
	Email    string
	Password string
}

// Attachment is a file joined to an email, held in memory.
type Attachment struct {
	Name        string
	ContentType string
	Content     []byte
}

type EmailService interface {
	Send(to string, subject string, templateName string, data interface{}, attachments ...Attachment) error
}
