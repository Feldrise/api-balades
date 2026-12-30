package email_test

import (
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"feldrise.com/balade/pkg/notifications/email"
	"feldrise.com/balade/pkg/valeurs"
)

const templatesPath = "../../../emails"

// hostile is typed by a person: it must be read as is, never as HTML.
const hostile = `<b>Léa</b> & "Tom" d'Ys <script>`

var saturday = email.At(date(2027, 1, 23, 14, 0))

func date(year int, month time.Month, day, hour, minute int) *time.Time {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		panic(err)
	}
	at := time.Date(year, month, day, hour, minute, 0, 0, paris)
	return &at
}

// samples holds an example of the six emails, each text typed by a person
// being the given one.
func samples(typed string) map[string]any {
	return map[string]any{
		"authentication": email.AuthenticationData{Code: "482915"},
		"reservation_confirmation": email.ReservationConfirmationData{
			Title: typed, Date: saturday, Location: typed, Status: "pending",
			Participants: []email.ReservationParticipantInfo{
				{Name: typed, PriceLabel: typed, Price: "30 €"},
				{Name: "Tom Exemple", PriceLabel: "Étudiant", Price: "20 €"},
			},
			HasPrices: true, EstimatedAmount: "50 €", PaymentEnabled: true,
			ReservationURL: "https://app.balade.test/mes-reservations/7",
		},
		"event_confirmation_request": email.EventConfirmationRequestData{
			FirstName: typed, LastName: typed, Title: typed, Date: saturday, Location: typed,
			ConfirmationDeadline: email.At(date(2027, 1, 23, 2, 0)),
			ConfirmationURL:      "https://app.balade.test/mes-reservations/7/confirmer",
			HasMissingPrices:     true,
		},
		"payment_confirmation": email.PaymentConfirmationData{
			Title: typed, Date: saturday, Location: typed, Amount: "50 €", PaidByCard: "20 €",
			GiftVoucherUses: []email.GiftVoucherUseInfo{{Kind: "Bon cadeau", Code: "••••5678", Amount: "30 €"}},
			ReservationURL:  "https://app.balade.test/mes-reservations/7",
		},
		"ramble_cancellation": email.RambleCancellationData{
			FirstName: typed, LastName: typed, Title: typed, Date: saturday, Location: typed,
			CancellationReason: typed, RamblesURL: "https://app.balade.test/balades",
		},
		"gift_voucher": email.GiftVoucherData{
			BuyerName: typed, BeneficiaryName: typed, Message: typed, Amount: "30 €",
			Code: "DEMO-1234-ABCD-5678", ExpiresAt: "2 décembre 2027",
			BalanceURL:    "https://app.balade.test/bon-cadeau/solde",
			NewsletterURL: "https://app.balade.test/bon-cadeau/solde#newsletter",
		},
	}
}

func rendered(t *testing.T, template string, data any) string {
	t.Helper()

	body, err := email.Render(templatesPath, template, data)
	if err != nil {
		t.Fatalf("rendering %s: %v", template, err)
	}
	return body
}

var (
	inline = regexp.MustCompile(`</?(b|span|a)( [^>]*)?>`)
	unseen = regexp.MustCompile(`(?s)<head>.*?</head>|<[^>]*>`)
	spaces = regexp.MustCompile(`[\s\x{a0}]+`)
	image  = regexp.MustCompile(`<img [^>]*>`)
)

// read is what a person reads in the email, images blocked.
func read(body string) string {
	text := html.UnescapeString(unseen.ReplaceAllString(inline.ReplaceAllString(body, ""), " "))
	return spaces.ReplaceAllString(text, " ")
}

func expectRead(t *testing.T, body string, expected ...string) {
	t.Helper()

	text := read(body)
	for _, e := range expected {
		if !strings.Contains(text, e) {
			t.Errorf("expected to read %q in the email, got %q", e, text)
		}
	}
}

func expectNotRead(t *testing.T, body string, unexpected ...string) {
	t.Helper()

	text := read(body)
	for _, u := range unexpected {
		if strings.Contains(text, u) {
			t.Errorf("expected not to read %q in the email, got %q", u, text)
		}
	}
}

func TestTheTextsTypedByPeopleAreReadAsTheyAreInEveryEmail(t *testing.T) {
	// How many texts typed by a person each email holds, at least.
	typed := map[string]int{
		"authentication": 0, "reservation_confirmation": 4, "event_confirmation_request": 4,
		"payment_confirmation": 2, "ramble_cancellation": 5, "gift_voucher": 3,
	}
	for template, data := range samples(hostile) {
		t.Run(template, func(t *testing.T) {
			body := rendered(t, template, data)

			if got := strings.Count(read(body), hostile); got < typed[template] {
				t.Errorf("expected to read the text %d times as typed, got %d in %s", typed[template], got, body)
			}
			for _, markup := range []string{"<b>Léa", "<script"} {
				if strings.Contains(body, markup) {
					t.Errorf("expected %q escaped, got %s", markup, body)
				}
			}
		})
	}
}

func TestEveryEmailTellsWhatHappenedAndWhatToDoNextWithoutItsImages(t *testing.T) {
	const ramble = "Samedi 23 janvier, 14h Initiation à la cueillette"
	expected := map[string][]string{
		"authentication":             {"Votre code de connexion", "482915", "expire dans 5 minutes"},
		"reservation_confirmation":   {"C'est réservé, à samedi 23 !", ramble, "Tom Exemple, Étudiant 20 €", "Montant estimé 50 €", "Trois jours avant la balade", "Voir ma réservation"},
		"event_confirmation_request": {"Votre balade approche", "avant samedi 23 janvier à 2h", ramble, "Le tarif de certains participants manque", "Confirmer qui vient"},
		"payment_confirmation":       {"Paiement reçu, merci", ramble, "Carte bancaire 20 €", "Bon cadeau ••••5678 30 €", "Total payé 50 €", "Voir ma réservation"},
		"ramble_cancellation":        {"La balade du 23 janvier est annulée", ramble, "Motif Initiation", "Si vous avez déjà payé, répondez à cet e-mail pour organiser votre remboursement.", "Voir les autres balades"},
		"gift_voucher":               {"Votre bon cadeau est prêt à offrir", "Bon cadeau de 30 €", "2 décembre 2027", "DEMO-1234-ABCD-5678", "app.balade.test/bon-cadeau/solde"},
	}
	for template, data := range samples("Initiation à la cueillette") {
		t.Run(template, func(t *testing.T) {
			body := rendered(t, template, data)

			expectRead(t, body, expected[template]...)
			expectRead(t, body, "Répondez à cet e-mail", "Balade EcoLogique, guides nature à Rennes et en Brocéliande.")
			for _, tag := range image.FindAllString(body, -1) {
				if !strings.Contains(tag, " alt=") {
					t.Errorf("expected a text for the image %s", tag)
				}
			}
		})
	}
}

func TestTheLinksOfTheEmailsLeadToTheApplication(t *testing.T) {
	links := map[string][]string{
		"reservation_confirmation":   {"https://app.balade.test/mes-reservations/7"},
		"event_confirmation_request": {"https://app.balade.test/mes-reservations/7/confirmer"},
		"payment_confirmation":       {"https://app.balade.test/mes-reservations/7"},
		"ramble_cancellation":        {"https://app.balade.test/balades"},
		"gift_voucher":               {"https://app.balade.test/bon-cadeau/solde", "https://app.balade.test/bon-cadeau/solde#newsletter"},
	}
	all := samples("Balade")
	for template, urls := range links {
		body := rendered(t, template, all[template])
		for _, url := range urls {
			if !strings.Contains(body, `href="`+url+`"`) {
				t.Errorf("%s: expected a link to %s, got %s", template, url, body)
			}
		}
	}
}

func TestEveryEmailAppliesTheDesignSystem(t *testing.T) {
	palette := map[string]bool{}
	for _, value := range valeurs.ParNom {
		palette[value] = true
	}
	for template, data := range samples("Balade des oiseaux") {
		t.Run(template, func(t *testing.T) {
			body := rendered(t, template, data)

			for _, expected := range []string{`<html lang="fr">`, `content="light only"`, `src="cid:logo.png"`} {
				if !strings.Contains(body, expected) {
					t.Errorf("expected %s in the email", expected)
				}
			}
			for _, former := range []string{"5ABA84", "ed8936", "f4f4f4", "border-left", "⚠", "écologique", "Écologique", "@import", "http-equiv", `src="http`, `class="`} {
				if strings.Contains(body, former) {
					t.Errorf("expected no %q in the email", former)
				}
			}

			for _, color := range regexp.MustCompile(`#[0-9A-Fa-f]{6}\b`).FindAllString(body, -1) {
				if !palette[color] {
					t.Errorf("expected only the colours of the design system, got %s", color)
				}
			}

			weight := len(body)
			for _, source := range regexp.MustCompile(`cid:([^"]+)"`).FindAllStringSubmatch(body, -1) {
				file, err := os.Stat(filepath.Join(templatesPath, "images", source[1]))
				if err != nil {
					t.Fatalf("an image of the email is missing: %v", err)
				}
				weight += int(file.Size())
			}
			if weight > 250_000 {
				t.Errorf("expected at most 250 kB with the images, got %d", weight)
			}
		})
	}
}

// top is the image that opens an email, above its title.
var top = regexp.MustCompile(`(?s)src="cid:haut-[a-z]+\.png".*<h1`)

func TestEveryEmailOpensWithAnImageExceptTheCancellation(t *testing.T) {
	for template, data := range samples("Balade des oiseaux") {
		t.Run(template, func(t *testing.T) {
			body := rendered(t, template, data)

			if template != "ramble_cancellation" {
				if !top.MatchString(body) {
					t.Errorf("expected an image above the title, got %s", body)
				}
				return
			}
			if images := image.FindAllString(body, -1); len(images) != 1 || !strings.Contains(images[0], "cid:logo.png") {
				t.Errorf("expected no image but the logo, got %q", images)
			}
		})
	}
}

func TestTheReservationEmailFollowsTheStateOfTheReservation(t *testing.T) {
	for _, c := range []struct {
		status, change, headline string
		image                    bool
		expected                 []string
	}{
		{"pending", "", "", true, []string{"C'est réservé, à samedi 23 !", "Rien n'est à payer pour le moment"}},
		{"confirmed", "", "", true, []string{"La balade a lieu dans moins de 3 jours", "Vous pouvez régler"}},
		{"waiting_list", "", "Vous êtes en liste d'attente", false, []string{"Il ne reste pas assez de places", "nous vous préviendrons"}},
		{"pending", "participants_added", "Participants ajoutés", true, []string{"Elle compte désormais 1 participant.", "Rien n'est à payer pour le moment"}},
		{"pending", "participants_removed", "Participants retirés", true, []string{"des participants ont été retirés"}},
		{"confirmed", "promoted", "Une place s'est libérée", true, []string{"quitte la liste d'attente", "confirmée"}},
		{"confirmed", "status_updated", "Réservation mise à jour", true, []string{"Votre réservation est confirmée"}},
		{"cancelled", "status_updated", "Réservation annulée", false, []string{"le guide a annulé votre réservation"}},
		{"cancelled", "participants_removed", "Réservation annulée", false, []string{"le dernier participant a été retiré"}},
	} {
		t.Run(c.status+" "+c.change, func(t *testing.T) {
			body := rendered(t, "reservation_confirmation", email.ReservationConfirmationData{
				Title: "Balade des oiseaux", Date: saturday, Location: "Parc des Gayeulles",
				Status: c.status, Change: c.change, Headline: c.headline, PaymentEnabled: true,
				Participants:   []email.ReservationParticipantInfo{{Name: "Claire Exemple"}},
				ReservationURL: "https://app.balade.test/mes-reservations/7",
			})

			expectRead(t, body, append(c.expected, c.headline, "Samedi 23 janvier, 14h")...)
			expectNotRead(t, body, "Montant estimé")
			if got := top.MatchString(body); got != c.image {
				t.Errorf("expected an image above the title: %t, got %t", c.image, got)
			}
		})
	}
}

func TestAnOptionalTextThatIsMissingTakesItsWholeLineAway(t *testing.T) {
	cancellation := rendered(t, "ramble_cancellation", email.RambleCancellationData{FirstName: "Claire", Title: "Balade", Location: "Parc"})
	expectRead(t, cancellation, "Bonjour Claire, nous sommes désolés", "La balade est annulée", "Date à confirmer")
	expectNotRead(t, cancellation, "Motif")

	voucher := rendered(t, "gift_voucher", email.GiftVoucherData{Offered: true, Amount: "30 €", Code: "DEMO-1234-ABCD-5678"})
	expectRead(t, voucher, "Un bon cadeau vous est offert", "Bonjour, Balade EcoLogique vous offre un bon cadeau de 30 €.")
	expectNotRead(t, voucher, "«", "merci pour votre achat")

	request := rendered(t, "event_confirmation_request", email.EventConfirmationRequestData{FirstName: "Claire", Title: "Balade", Date: saturday, ConfirmationDeadline: saturday})
	expectNotRead(t, request, "À préciser")
}

func TestTheDatesAreInFrenchAndParisTime(t *testing.T) {
	summer := time.Date(2030, 6, 1, 7, 5, 0, 0, time.UTC)
	at := email.At(&summer)
	for got, expected := range map[string]string{
		at.String():     "Samedi 1er juin, 9h05",
		at.Day():        "samedi 1er juin",
		at.DayAndHour(): "samedi 1er juin à 9h05",
	} {
		if got != expected {
			t.Errorf("expected %q, got %q", expected, got)
		}
	}
	for cents, expected := range map[int64]string{0: "0 €", 1250: "12,50 €", 3000: "30 €", 120005: "1 200,05 €"} {
		if got := email.FormatCents(cents); got != expected {
			t.Errorf("expected %q, got %q", expected, got)
		}
	}
}
