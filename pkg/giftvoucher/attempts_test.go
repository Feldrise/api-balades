package giftvoucher_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"feldrise.com/balade/pkg/testharness"
)

func lookupFrom(h *testharness.Harness, client testharness.Client, code string) *testharness.Response {
	return h.DoFrom(client, http.MethodPost, "/gift-vouchers/lookup", map[string]any{"code": code}, "")
}

func from(address string) testharness.Client {
	return testharness.Client{RemoteAddr: address + ":4242"}
}

// guessUnknownCodes looks up count unknown codes from the client.
func guessUnknownCodes(t *testing.T, h *testharness.Harness, client testharness.Client, count int) {
	t.Helper()

	for i := range count {
		if response := lookupFrom(h, client, fmt.Sprintf("WRNG-CODE-%04d", i)); response.Code != http.StatusNotFound {
			t.Fatalf("unknown code %d: expected 404, got %d: %s", i, response.Code, response.Body)
		}
	}
}

func TestLookupsAreRefusedForAnHourAfter10UnknownCodesFromTheSameAddress(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, aliceBuys(5000))
	code := lastCode(t, h)
	guesser, neighbour := from("203.0.113.7"), from("198.51.100.20")

	for range 20 {
		if response := lookupFrom(h, guesser, code); response.Code != http.StatusOK {
			t.Fatalf("known code: expected 200, got %d: %s", response.Code, response.Body)
		}
	}
	guessUnknownCodes(t, h, guesser, 10)

	expectReason(t, lookupFrom(h, guesser, code), http.StatusTooManyRequests, "too_many_attempts")
	if response := lookupFrom(h, neighbour, code); response.Code != http.StatusOK {
		t.Errorf("another address: expected 200, got %d: %s", response.Code, response.Body)
	}

	h.Clock.Advance(59 * time.Minute)
	expectReason(t, lookupFrom(h, guesser, code), http.StatusTooManyRequests, "too_many_attempts")
	h.Clock.Advance(time.Minute)
	if response := lookupFrom(h, guesser, code); response.Code != http.StatusOK {
		t.Errorf("an hour later: expected 200, got %d: %s", response.Code, response.Body)
	}
}

func TestAForwardedAddressIsTrustedOnlyFromAProxyOfThePrivateNetwork(t *testing.T) {
	h := testharness.New(t)
	guesser := from("203.0.113.7")
	guessUnknownCodes(t, h, guesser, 10)

	// The guesser cannot pass for another client.
	disguised := guesser
	disguised.Headers = map[string]string{"X-Forwarded-For": "198.51.100.20"}
	expectReason(t, lookupFrom(h, disguised, "ABCD-EFGH-JKMN-PQRS"), http.StatusTooManyRequests, "too_many_attempts")

	// Behind the reverse proxy, each client is told by the address it forwards.
	proxied := func(address string) testharness.Client {
		return testharness.Client{RemoteAddr: "172.18.0.1:5555", Headers: map[string]string{"X-Forwarded-For": "6.6.6.6, " + address}}
	}
	guessUnknownCodes(t, h, proxied("198.51.100.30"), 10)
	expectReason(t, lookupFrom(h, proxied("198.51.100.30"), "ABCD-EFGH-JKMN-PQRS"), http.StatusTooManyRequests, "too_many_attempts")
	if response := lookupFrom(h, proxied("198.51.100.31"), "ABCD-EFGH-JKMN-PQRS"); response.Code != http.StatusNotFound {
		t.Errorf("another client behind the proxy: expected 404, got %d: %s", response.Code, response.Body)
	}
}
