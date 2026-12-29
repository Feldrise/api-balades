package giftvoucher_test

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

func aliceBuysAndSubscribes(amount int64) purchasePayload {
	payload := aliceBuys(amount)
	payload.Newsletter = true
	return payload
}

func TestTheBuyerTickingTheNewsletterIsSubscribedOnceThePaymentSucceeds(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	if response := purchase(h, aliceBuysAndSubscribes(5000)); response.Code != http.StatusCreated {
		t.Fatalf("purchase: expected 201, got %d: %s", response.Code, response.Body)
	}
	if subscribed := h.Newsletter.Subscribed(); len(subscribed) != 0 {
		t.Fatalf("expected nobody subscribed before the payment, got %v", subscribed)
	}

	paymentIntent := h.Stripe.PaymentIntents()[0].ID
	for range 2 {
		if response := h.SendStripeWebhook(collector, "payment_intent.succeeded", paymentIntent); response.Code != http.StatusOK {
			t.Fatalf("payment succeeded: expected 200, got %d: %s", response.Code, response.Body)
		}
	}

	if subscribed := h.Newsletter.Subscribed(); !slices.Equal(subscribed, []string{"alice@example.com"}) {
		t.Errorf("expected the buyer subscribed once, got %v", subscribed)
	}
}

func TestABuyerNotTickingTheNewsletterIsNeverSubscribed(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")

	buy(t, h, collector, aliceBuys(5000))

	if subscribed := h.Newsletter.Subscribed(); len(subscribed) != 0 {
		t.Errorf("expected nobody subscribed, got %v", subscribed)
	}
}

func TestABuyerWhosePaymentFailsIsNeverSubscribed(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	if response := purchase(h, aliceBuysAndSubscribes(5000)); response.Code != http.StatusCreated {
		t.Fatalf("purchase: expected 201, got %d: %s", response.Code, response.Body)
	}
	paymentIntent := h.Stripe.PaymentIntents()[0].ID

	for _, event := range []string{"payment_intent.payment_failed", "payment_intent.canceled"} {
		if response := h.SendStripeWebhook(collector, event, paymentIntent); response.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", event, response.Code, response.Body)
		}
	}

	if subscribed := h.Newsletter.Subscribed(); len(subscribed) != 0 {
		t.Errorf("expected nobody subscribed, got %v", subscribed)
	}
}

func TestTheVoucherIsIssuedAndEmailedEvenWhenTheSubscriptionFails(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	h.Newsletter.SetFailing(true)

	// buy fails unless the webhook answers 200.
	buy(t, h, collector, aliceBuysAndSubscribes(5000))

	sent := h.Emails.SentWithTemplate("gift_voucher")
	if len(sent) != 1 {
		t.Fatalf("expected the voucher emailed once, got %d", len(sent))
	}
	if code := codePattern.FindString(sent[0].Body); code == "" {
		t.Fatalf("expected the code in the email, got %s", sent[0].Body)
	} else if response := lookup(h, code); response.Code != http.StatusOK {
		t.Errorf("expected the voucher issued, got %d: %s", response.Code, response.Body)
	}

	// The subscription is not tried again when Stripe delivers the event again.
	h.Newsletter.SetFailing(false)
	paymentIntent := h.Stripe.PaymentIntents()[0].ID
	if response := h.SendStripeWebhook(collector, "payment_intent.succeeded", paymentIntent); response.Code != http.StatusOK {
		t.Fatalf("replayed event: expected 200, got %d: %s", response.Code, response.Body)
	}
	if subscribed := h.Newsletter.Subscribed(); len(subscribed) != 0 {
		t.Errorf("expected the failed subscription not retried, got %v", subscribed)
	}
}

func TestTheVoucherEmailInvitesToSubscribeToTheNewsletter(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, aliceBuys(5000))

	body := h.Emails.SentWithTemplate("gift_voucher")[0].Body
	invitation := "Les balades sont publiées au fil de l'année, au moins un mois à l'avance : inscrivez-vous à la newsletter pour être prévenu"
	if !strings.Contains(visibleText(body), invitation) {
		t.Errorf("expected the invitation to the newsletter in the email, got %s", body)
	}
	if !strings.Contains(body, `href="https://app.balade.test/bon-cadeau/solde#newsletter"`) {
		t.Errorf("expected a link to the subscription in the email, got %s", body)
	}
}

var htmlTag = regexp.MustCompile(`<[^>]*>`)

// visibleText returns the text of the HTML, without its tags and with its
// spaces collapsed.
func visibleText(html string) string {
	html = strings.ReplaceAll(html, "&nbsp;", " ")
	return strings.Join(strings.Fields(htmlTag.ReplaceAllString(html, " ")), " ")
}
