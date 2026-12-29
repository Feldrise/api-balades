package reservation

import (
	"fmt"
	"log"
	"math"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/notifications/email"
)

// Changes told by the reservation summary email.
const (
	changeNone                = ""
	changeParticipantsAdded   = "participants_added"
	changeParticipantsRemoved = "participants_removed"
	changePromoted            = "promoted"
	changeStatusUpdated       = "status_updated"
)

// headline tells what happened to the reservation. It is empty for a new
// reservation with its places, which has a title and a subject of its own.
func headline(status string, change string) string {
	if status == dbmodel.ReservationStatusCancelled {
		return "Réservation annulée"
	}
	switch change {
	case changeParticipantsAdded:
		return "Participants ajoutés"
	case changeParticipantsRemoved:
		return "Participants retirés"
	case changePromoted:
		return "Une place s'est libérée"
	case changeStatusUpdated:
		return "Réservation mise à jour"
	}
	if status == dbmodel.ReservationStatusWaitingList {
		return "Vous êtes en liste d'attente"
	}
	return ""
}

// reservationSubject tells the fact and the day of the ramble.
func reservationSubject(headline string, date email.Moment) string {
	if headline != "" {
		return email.SubjectOn(headline, date)
	}
	if !date.Known() {
		return "C'est réservé"
	}
	return "C'est réservé, à " + date.Day()
}

// sendReservationConfirmationEmail sends the summary of a new reservation to the booker.
func (config *Config) sendReservationConfirmationEmail(reservation *dbmodel.Reservation) {
	config.sendReservationEmail(reservation, changeNone)
}

// sendReservationEmail sends the reservation summary, after change, to the
// booker only. A failure is logged without failing the request.
func (config *Config) sendReservationEmail(reservation *dbmodel.Reservation, change string) {
	ramble := reservation.Ramble

	participants := make([]email.ReservationParticipantInfo, len(reservation.Participants))
	for i, participant := range reservation.Participants {
		participants[i] = email.ReservationParticipantInfo{
			Name:         participant.FirstName + " " + participant.LastName,
			PriceLabel:   participant.PriceLabel,
			Price:        formatEuros(ramble.PriceAmount(participant.PriceLabel)),
			PriceMissing: ramble.PriceMissing(participant.PriceLabel),
		}
	}

	data := email.ReservationConfirmationData{
		Title:            ramble.Title,
		Date:             email.At(ramble.Date),
		Location:         formatLocation(ramble.Location),
		Status:           reservation.Status,
		Change:           change,
		Headline:         headline(reservation.Status, change),
		Participants:     participants,
		HasPrices:        len(ramble.Prices) > 0,
		EstimatedAmount:  email.FormatCents(reservation.EstimatedAmount()),
		HasMissingPrices: reservation.HasMissingPrices(),
		PaymentEnabled:   ramble.PaymentEnabled,
		ReservationURL:   fmt.Sprintf("%s/mes-reservations/%d", config.ApplicationURL, reservation.ID),
	}

	err := config.EmailService.Send(
		reservation.ContactEmail,
		reservationSubject(data.Headline, data.Date),
		"reservation_confirmation",
		data,
	)
	if err != nil {
		log.Printf("Failed to send reservation email for reservation %d: %v", reservation.ID, err)
	}
}

func formatEuros(amount float64) string {
	return email.FormatCents(int64(math.Round(amount * 100)))
}

func formatLocation(location *string) string {
	if location == nil {
		return "Lieu à confirmer"
	}
	return *location
}
