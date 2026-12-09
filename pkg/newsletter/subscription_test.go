package newsletter_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"feldrise.com/balade/pkg/notifications/newsletter"
	"feldrise.com/balade/pkg/testharness"
)

func subscribe(h *testharness.Harness, email string) *testharness.Response {
	return h.Do(http.MethodPost, "/newsletter/subscriptions", map[string]any{"email": email}, "")
}

func TestAValidEmailIsSubscribedOnce(t *testing.T) {
	h := testharness.New(t)

	if response := subscribe(h, "alice@example.com"); response.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", response.Code, response.Body)
	}

	if subscribed := h.Newsletter.Subscribed(); !slices.Equal(subscribed, []string{"alice@example.com"}) {
		t.Errorf("expected alice@example.com subscribed once, got %v", subscribed)
	}
}

type errorBody struct {
	Reason string `json:"reason"`
}

func expectReason(t *testing.T, response *testharness.Response, code int, reason string) {
	t.Helper()

	if response.Code != code {
		t.Fatalf("expected %d %s, got %d: %s", code, reason, response.Code, response.Body)
	}
	var body errorBody
	response.JSON(t, &body)
	if body.Reason != reason {
		t.Errorf("expected reason %s, got %q", reason, body.Reason)
	}
}

func TestAnInvalidEmailIsRefusedWithoutSubscribingAnything(t *testing.T) {
	h := testharness.New(t)

	for _, email := range []string{"", "   ", "alice", "alice@", "Alice <alice@example.com>"} {
		expectReason(t, subscribe(h, email), http.StatusBadRequest, "invalid_email")
	}
	expectReason(t, h.Do(http.MethodPost, "/newsletter/subscriptions", map[string]any{}, ""), http.StatusBadRequest, "invalid_email")

	if subscribed := h.Newsletter.Subscribed(); len(subscribed) != 0 {
		t.Errorf("expected nothing subscribed, got %v", subscribed)
	}
}

func subscribeFrom(h *testharness.Harness, address string, email string) *testharness.Response {
	client := testharness.Client{RemoteAddr: address + ":4242"}
	return h.DoFrom(client, http.MethodPost, "/newsletter/subscriptions", map[string]any{"email": email}, "")
}

func TestSubscriptionsAreRefusedForAnHourAfter5FromTheSameAddress(t *testing.T) {
	h := testharness.New(t)
	flooder, neighbour := "203.0.113.7", "198.51.100.20"

	for i := range 5 {
		if response := subscribeFrom(h, flooder, fmt.Sprintf("person%d@example.com", i)); response.Code != http.StatusAccepted {
			t.Fatalf("subscription %d: expected 202, got %d: %s", i+1, response.Code, response.Body)
		}
	}

	expectReason(t, subscribeFrom(h, flooder, "one-more@example.com"), http.StatusTooManyRequests, "too_many_attempts")
	if subscribed := h.Newsletter.Subscribed(); len(subscribed) != 5 {
		t.Errorf("expected nothing more subscribed once refused, got %v", subscribed)
	}
	if response := subscribeFrom(h, neighbour, "neighbour@example.com"); response.Code != http.StatusAccepted {
		t.Errorf("another address: expected 202, got %d: %s", response.Code, response.Body)
	}

	h.Clock.Advance(59 * time.Minute)
	expectReason(t, subscribeFrom(h, flooder, "one-more@example.com"), http.StatusTooManyRequests, "too_many_attempts")
	h.Clock.Advance(time.Minute)
	if response := subscribeFrom(h, flooder, "one-more@example.com"); response.Code != http.StatusAccepted {
		t.Errorf("an hour later: expected 202, got %d: %s", response.Code, response.Body)
	}
}

func TestInvalidEmailsDoNotCountTowardsTheLimit(t *testing.T) {
	h := testharness.New(t)
	client := "203.0.113.7"

	for range 5 {
		expectReason(t, subscribeFrom(h, client, "not-an-email"), http.StatusBadRequest, "invalid_email")
	}

	if response := subscribeFrom(h, client, "alice@example.com"); response.Code != http.StatusAccepted {
		t.Errorf("after invalid emails: expected 202, got %d: %s", response.Code, response.Body)
	}
}

func TestTheNewsletterIsUnavailableWithoutConfiguration(t *testing.T) {
	h := testharness.New(t, testharness.WithNewsletterSettings(newsletter.Settings{}))

	expectReason(t, subscribe(h, "alice@example.com"), http.StatusServiceUnavailable, "newsletter_unavailable")
}

func TestTheNewsletterIsUnavailableWhenTheShowcaseSiteFails(t *testing.T) {
	h := testharness.New(t)
	h.Newsletter.SetFailing(true)

	expectReason(t, subscribe(h, "alice@example.com"), http.StatusServiceUnavailable, "newsletter_unavailable")
}

// plugin stands for the balade-newsletter WordPress plugin, answering status
// and recording the secret and the email of each call.
type plugin struct {
	status  int
	secrets []string
	emails  []string
}

func (p *plugin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	p.secrets = append(p.secrets, r.Header.Get(newsletter.SecretHeader))
	p.emails = append(p.emails, body.Email)
	w.WriteHeader(p.status)
}

func TestTheEmailIsHandedToThePluginWithTheSharedSecret(t *testing.T) {
	stub := &plugin{status: http.StatusOK}
	server := httptest.NewServer(stub)
	defer server.Close()
	h := testharness.New(t, testharness.WithNewsletterSettings(newsletter.Settings{URL: server.URL, Secret: "s3cret"}))

	if response := subscribe(h, " alice@example.com "); response.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", response.Code, response.Body)
	}
	if !slices.Equal(stub.emails, []string{"alice@example.com"}) || !slices.Equal(stub.secrets, []string{"s3cret"}) {
		t.Errorf("expected alice@example.com handed once with the secret, got emails %v and secrets %v", stub.emails, stub.secrets)
	}

	stub.status = http.StatusInternalServerError
	expectReason(t, subscribe(h, "bob@example.com"), http.StatusServiceUnavailable, "newsletter_unavailable")
}
