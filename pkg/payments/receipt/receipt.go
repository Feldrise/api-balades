// Package receipt tells the booker, by email, that the reservation is paid.
package receipt

import (
	"fmt"
	"log"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/notifications/email"
)

// Notifier sends the email telling the booker that the reservation is paid,
// by card and gift vouchers.
type Notifier struct {
	reservations   dbmodel.ReservationRepository
	emails         email.EmailService
	applicationURL string
}

func NewNotifier(reservations dbmodel.ReservationRepository, emails email.EmailService, applicationURL string) *Notifier {
	return &Notifier{reservations: reservations, emails: emails, applicationURL: applicationURL}
}

const subject = "Paiement reçu - Balade Écologique"

// ReservationPaid emails the booker the payment of the reservation, unless it
// has something left to pay. A failure is only logged: the payment stands.
func (n *Notifier) ReservationPaid(reservationID uint) {
	reservation, err := n.reservations.FindByID(reservationID)
	if err != nil || reservation == nil {
		log.Printf("Failed to find reservation %d to email its payment: %v", reservationID, err)
		return
	}
	if reservation.AmountDue() > 0 || reservation.AmountPaid() == 0 {
		return
	}

	model := reservation.ToModel()
	uses := make([]email.GiftVoucherUseInfo, 0, len(model.GiftVoucherUses))
	for _, use := range model.GiftVoucherUses {
		if use.NetAmount == 0 {
			continue
		}
		kind := "Bon cadeau"
		if use.Kind == dbmodel.GiftVoucherKindOffered {
			kind = "Bon offert"
		}
		uses = append(uses, email.GiftVoucherUseInfo{Kind: kind, Code: use.Code, Amount: email.FormatCents(use.NetAmount)})
	}
	data := email.PaymentConfirmationData{
		Title:           reservation.Ramble.Title,
		Date:            email.FormatDate(reservation.Ramble.Date),
		Location:        "Lieu à confirmer",
		Amount:          email.FormatCents(reservation.AmountPaid()),
		GiftVoucherUses: uses,
		ReservationURL:  fmt.Sprintf("%s/mes-reservations/%d", n.applicationURL, reservation.ID),
	}
	if reservation.Ramble.Location != nil {
		data.Location = *reservation.Ramble.Location
	}
	if paid := reservation.AmountPaidByCard(); paid > 0 {
		data.PaidByCard = email.FormatCents(paid)
	}

	if err := n.emails.Send(reservation.ContactEmail, subject, "payment_confirmation", data); err != nil {
		log.Printf("Failed to email the payment of reservation %d: %v", reservationID, err)
	}
}
