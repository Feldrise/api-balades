package giftvoucher_test

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/testharness"
)

type debtLineView struct {
	Kind          string `json:"kind"`
	ID            uint   `json:"id"`
	UseID         uint   `json:"use_id"`
	ReservationID uint   `json:"reservation_id"`
	RambleTitle   string `json:"ramble_title"`
	Code          string `json:"code"`
	Amount        int64  `json:"amount"`
}

type guideBalanceView struct {
	CollectorGuideID uint           `json:"collector_guide_id"`
	GuideID          uint           `json:"guide_id"`
	GuideName        string         `json:"guide_name"`
	Total            int64          `json:"total"`
	Lines            []debtLineView `json:"lines"`
}

type debtsView struct {
	Debts   []guideBalanceView `json:"debts"`
	Offered []guideBalanceView `json:"offered"`
}

func debts(t *testing.T, h *testharness.Harness, token string) debtsView {
	t.Helper()

	response := h.Do(http.MethodGet, "/gift-vouchers/debts", nil, token)
	if response.Code != http.StatusOK {
		t.Fatalf("debts: expected 200, got %d: %s", response.Code, response.Body)
	}
	var body debtsView
	response.JSON(t, &body)
	return body
}

// rambleOf is a ramble of 25,00 € a place with online payment to the guide,
// open to confirmation.
func rambleOf(h *testharness.Harness, guide *dbmodel.Guide) *dbmodel.Ramble {
	date := h.Clock.Now().Add(48 * time.Hour)
	return h.CreateRamble(testharness.RambleOptions{
		Title:           "Balade de " + guide.Email,
		Date:            &date,
		MaxParticipants: testharness.Int(20),
		Prices:          []testharness.Price{{Label: "Adulte", Amount: 25}},
		PaymentGuide:    guide,
	})
}

// payingGuide is a guide with online payment and an account.
func payingGuide(h *testharness.Harness, address string) *dbmodel.Guide {
	return h.CreatePayingGuide(h.CreateUser(address, "guide"))
}

func amountsOf(lines []debtLineView) []int64 {
	amounts := []int64{}
	for _, line := range lines {
		amounts = append(amounts, line.Amount)
	}
	return amounts
}

func TestTheCollectorOwesEachGuideTheNetUsesOfBoughtVouchersOnTheirRamblesOnly(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	val := payingGuide(h, "val@example.com")
	ofVal, ofVera := rambleOf(h, val), rambleOf(h, vera)
	bought := h.BuyGiftVoucher(vera, 10000)
	h.PayWithGiftVoucher(ofVal, bought)
	recredited, use := h.PayWithGiftVoucher(ofVal, bought)
	h.RecreditGiftVoucherUse(recredited, use, 1000)
	h.PayWithGiftVoucher(ofVera, bought)
	offered := h.OfferGiftVoucher(vera, 3000)
	h.PayWithGiftVoucher(ofVal, offered)

	got := debts(t, h, collectorToken(h, vera))

	if len(got.Debts) != 1 {
		t.Fatalf("expected a debt to Val only, got %+v", got.Debts)
	}
	if debt := got.Debts[0]; debt.GuideID != val.ID || debt.CollectorGuideID != vera.ID || debt.Total != 4000 || !slices.Equal(amountsOf(debt.Lines), []int64{2500, 1500}) {
		t.Errorf("expected 40,00 € owed to Val for the net uses of 25,00 € and 15,00 €, got %+v", debt)
	}
	if debt := got.Debts[0]; debt.Lines[0].Kind != "use" || debt.Lines[0].RambleTitle != ofVal.Title || debt.Lines[0].Code == "" {
		t.Errorf("expected the lines to tell the use, its ramble and its code, got %+v", debt.Lines[0])
	}
	if len(got.Offered) != 1 || got.Offered[0].GuideID != val.ID || got.Offered[0].Total != 2500 || len(got.Offered[0].Lines) != 1 {
		t.Errorf("expected the 25,00 € paid to Val by an offered voucher apart, got %+v", got.Offered)
	}
}

type payoutView struct {
	ID               uint           `json:"id"`
	CollectorGuideID uint           `json:"collector_guide_id"`
	GuideID          uint           `json:"guide_id"`
	PaidOn           string         `json:"paid_on"`
	Amount           int64          `json:"amount"`
	CancelledAt      *time.Time     `json:"cancelled_at"`
	Lines            []debtLineView `json:"lines"`
}

func payOut(h *testharness.Harness, payload map[string]any, token string) *testharness.Response {
	return h.Do(http.MethodPost, "/gift-vouchers/payouts", payload, token)
}

func expectPaidOut(t *testing.T, response *testharness.Response) payoutView {
	t.Helper()

	if response.Code != http.StatusCreated {
		t.Fatalf("paying out: expected 201, got %d: %s", response.Code, response.Body)
	}
	var payout payoutView
	response.JSON(t, &payout)
	return payout
}

// debtTo returns what is owed to the guide, nil when nothing.
func debtTo(got debtsView, guide *dbmodel.Guide) *guideBalanceView {
	for i := range got.Debts {
		if got.Debts[i].GuideID == guide.ID {
			return &got.Debts[i]
		}
	}
	return nil
}

func TestAPayoutSettlesTheLinesCheckedAndARecreditOfAUseSettledIsOwedBackAsANegativeLine(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	token := collectorToken(h, vera)
	val := payingGuide(h, "val@example.com")
	ofVal := rambleOf(h, val)
	code := h.BuyGiftVoucher(vera, 20000)
	first, firstUse := h.PayWithGiftVoucher(ofVal, code)
	_, secondUse := h.PayWithGiftVoucher(ofVal, code)

	payout := expectPaidOut(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-05", "use_ids": []uint{firstUse}}, token))

	if payout.Amount != 2500 || payout.PaidOn != "2026-12-05" || payout.GuideID != val.ID || payout.CollectorGuideID != vera.ID || len(payout.Lines) != 1 || payout.Lines[0].UseID != firstUse {
		t.Errorf("expected a payout of 25,00 € to Val settling the first use, got %+v", payout)
	}
	if debt := debtTo(debts(t, h, token), val); debt == nil || debt.Total != 2500 || len(debt.Lines) != 1 || debt.Lines[0].UseID != secondUse {
		t.Errorf("expected the second use only still owed, got %+v", debt)
	}

	// The use settled is recredited: Val owes it back, down to a negative total.
	h.RecreditGiftVoucherUse(first, firstUse, 1000)
	h.RecreditGiftVoucherUse(first, firstUse, 500)
	expectPaidOut(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-06", "use_ids": []uint{secondUse}}, token))
	debt := debtTo(debts(t, h, token), val)
	if debt == nil || debt.Total != -1500 || !slices.Equal(amountsOf(debt.Lines), []int64{-1000, -500}) || debt.Lines[0].Kind != "adjustment" || debt.Lines[0].UseID != firstUse {
		t.Fatalf("expected Val to owe back the recredits of 10,00 € and 5,00 €, got %+v", debt)
	}
	expectReason(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-07"}, token), http.StatusConflict, "payout_not_positive")

	// The next payout deducts them, every line being settled by default.
	_, thirdUse := h.PayWithGiftVoucher(ofVal, code)
	payout = expectPaidOut(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-08"}, token))
	if payout.Amount != 1000 || len(payout.Lines) != 3 || payout.Lines[2].UseID != thirdUse {
		t.Errorf("expected a payout of 10,00 €: the third use of 25,00 € minus the adjustments, got %+v", payout)
	}
	if debt := debtTo(debts(t, h, token), val); debt != nil {
		t.Errorf("expected nothing owed to Val any more, got %+v", debt)
	}
	expectReason(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-09", "use_ids": []uint{thirdUse}}, token), http.StatusConflict, "payout_line_unavailable")
}

func cancelPayout(h *testharness.Harness, id uint, token string) *testharness.Response {
	return h.Do(http.MethodPost, "/gift-vouchers/payouts/"+itoa(id)+"/cancel", nil, token)
}

func payouts(t *testing.T, h *testharness.Harness, token string) []payoutView {
	t.Helper()

	response := h.Do(http.MethodGet, "/gift-vouchers/payouts", nil, token)
	if response.Code != http.StatusOK {
		t.Fatalf("payouts: expected 200, got %d: %s", response.Code, response.Body)
	}
	var body []payoutView
	response.JSON(t, &body)
	return body
}

func TestACancelledPayoutMakesTheLinesItSettledDueAgain(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	token := collectorToken(h, vera)
	val := payingGuide(h, "val@example.com")
	ofVal := rambleOf(h, val)
	code := h.BuyGiftVoucher(vera, 20000)
	first, firstUse := h.PayWithGiftVoucher(ofVal, code)
	_, secondUse := h.PayWithGiftVoucher(ofVal, code)
	settlingFirst := expectPaidOut(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-05", "use_ids": []uint{firstUse}}, token))
	h.RecreditGiftVoucherUse(first, firstUse, 1000)
	settlingRest := expectPaidOut(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-06"}, token))
	if settlingRest.Amount != 1500 {
		t.Fatalf("expected the second use of 25,00 € minus the recredit of 10,00 € paid out, got %+v", settlingRest)
	}

	if response := cancelPayout(h, settlingFirst.ID, token); response.Code != http.StatusOK {
		t.Fatalf("cancelling the payout: expected 200, got %d: %s", response.Code, response.Body)
	}
	// The recredit was deducted from the other payout: the first use is due whole.
	if debt := debtTo(debts(t, h, token), val); debt == nil || debt.Total != 2500 || len(debt.Lines) != 1 || debt.Lines[0].UseID != firstUse {
		t.Errorf("expected the first use of 25,00 € due again, got %+v", debt)
	}
	expectReason(t, cancelPayout(h, settlingFirst.ID, token), http.StatusConflict, "payout_cancelled")

	cancelPayout(h, settlingRest.ID, token)
	if debt := debtTo(debts(t, h, token), val); debt == nil || debt.Total != 4000 || !slices.Equal(amountsOf(debt.Lines), []int64{1500, 2500}) || debt.Lines[1].UseID != secondUse {
		t.Errorf("expected both uses due for their net, 15,00 € and 25,00 €, got %+v", debt)
	}

	history := payouts(t, h, token)
	if len(history) != 2 || history[0].ID != settlingRest.ID || history[0].CancelledAt == nil || history[1].CancelledAt == nil || history[0].Amount != 1500 {
		t.Errorf("expected both payouts, latest first, cancelled with their amount kept, got %+v", history)
	}
}

func TestACancelledPayoutKeepsInItsHistoryTheLinesItSettledForTheirAmountThen(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	token := collectorToken(h, vera)
	val := payingGuide(h, "val@example.com")
	ofVal := rambleOf(h, val)
	code := h.BuyGiftVoucher(vera, 20000)
	first, firstUse := h.PayWithGiftVoucher(ofVal, code)
	_, secondUse := h.PayWithGiftVoucher(ofVal, code)
	settlingFirst := expectPaidOut(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-05", "use_ids": []uint{firstUse}}, token))
	h.RecreditGiftVoucherUse(first, firstUse, 1000)
	settlingRest := expectPaidOut(t, payOut(h, map[string]any{"guide_id": val.ID, "paid_on": "2026-12-06"}, token))

	cancelPayout(h, settlingRest.ID, token)
	cancelPayout(h, settlingFirst.ID, token)

	history := payouts(t, h, token)
	if len(history) != 2 {
		t.Fatalf("expected both payouts in the history, got %+v", history)
	}
	if rest := history[0]; rest.ID != settlingRest.ID || len(rest.Lines) != 2 ||
		rest.Lines[0].Kind != "use" || rest.Lines[0].UseID != secondUse || rest.Lines[0].Amount != 2500 ||
		rest.Lines[1].Kind != "adjustment" || rest.Lines[1].UseID != firstUse || rest.Lines[1].Amount != -1000 || rest.Lines[1].Code == "" {
		t.Errorf("expected the cancelled payout of the second use of 25,00 € and the recredit of 10,00 € to keep both lines, got %+v", rest)
	}
	if first := history[1]; first.ID != settlingFirst.ID || len(first.Lines) != 1 || first.Lines[0].UseID != firstUse || first.Lines[0].Amount != 2500 {
		t.Errorf("expected the cancelled payout of the first use to keep it for its 25,00 € then, got %+v", first)
	}
}

func TestTheDebtOfAVoucherStaysWithTheCollectorWhoCollectedItAfterTheCollectorChanges(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	soldByVera := h.BuyGiftVoucher(vera, 10000)
	val := h.DesignateCollector("val@example.com")
	soldByVal := h.BuyGiftVoucher(val, 10000)
	tom := payingGuide(h, "tom@example.com")
	h.PayWithGiftVoucher(rambleOf(h, tom), soldByVera)
	h.PayWithGiftVoucher(rambleOf(h, vera), soldByVera)
	h.PayWithGiftVoucher(rambleOf(h, vera), soldByVal)
	veraToken, valToken := collectorToken(h, vera), collectorToken(h, val)

	ofVera := debts(t, h, veraToken)
	if len(ofVera.Debts) != 1 || ofVera.Debts[0].GuideID != tom.ID || ofVera.Debts[0].Total != 2500 {
		t.Errorf("expected Vera, former collector, to still owe Tom the use of her voucher, got %+v", ofVera.Debts)
	}
	ofVal := debts(t, h, valToken)
	if len(ofVal.Debts) != 1 || ofVal.Debts[0].GuideID != vera.ID || ofVal.Debts[0].CollectorGuideID != val.ID || ofVal.Debts[0].Total != 2500 {
		t.Errorf("expected Val to owe Vera the use of his voucher on her ramble only, got %+v", ofVal.Debts)
	}

	expectReason(t, payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-05"}, valToken), http.StatusConflict, "payout_not_positive")
	if response := payOut(h, map[string]any{"collector_guide_id": vera.ID, "guide_id": tom.ID, "paid_on": "2026-12-05"}, valToken); response.Code != http.StatusForbidden {
		t.Errorf("expected Val not to pay out for Vera, got %d: %s", response.Code, response.Body)
	}
	expectPaidOut(t, payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-05"}, veraToken))
	if got := debts(t, h, veraToken); len(got.Debts) != 0 {
		t.Errorf("expected Vera to owe nothing once she paid out Tom, got %+v", got.Debts)
	}
}

type owedView struct {
	Due     []guideBalanceView `json:"due"`
	Payouts []payoutView       `json:"payouts"`
	Offered []guideBalanceView `json:"offered"`
}

func owed(t *testing.T, h *testharness.Harness, token string) owedView {
	t.Helper()

	response := h.Do(http.MethodGet, "/gift-vouchers/owed", nil, token)
	if response.Code != http.StatusOK {
		t.Fatalf("owed: expected 200, got %d: %s", response.Code, response.Body)
	}
	var body owedView
	response.JSON(t, &body)
	return body
}

func TestEachGuideSeesWhatHeIsOwedWhatWasPaidOutToHimAndApartWhatOfferedVouchersPaid(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	veraToken := collectorToken(h, vera)
	tomUser := h.CreateUser("tom@example.com", "guide")
	tom := h.CreatePayingGuide(tomUser)
	tomToken := h.Token(tomUser)
	ofTom := rambleOf(h, tom)
	code := h.BuyGiftVoucher(vera, 10000)
	_, firstUse := h.PayWithGiftVoucher(ofTom, code)
	h.PayWithGiftVoucher(ofTom, code)
	h.PayWithGiftVoucher(ofTom, h.OfferGiftVoucher(vera, 2000))
	paid := expectPaidOut(t, payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-05", "use_ids": []uint{firstUse}}, veraToken))
	mistaken := expectPaidOut(t, payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-06"}, veraToken))
	cancelPayout(h, mistaken.ID, veraToken)

	got := owed(t, h, tomToken)

	if len(got.Due) != 1 || got.Due[0].CollectorGuideID != vera.ID || got.Due[0].Total != 2500 || len(got.Due[0].Lines) != 1 {
		t.Errorf("expected Vera to owe Tom the second use of 25,00 €, got %+v", got.Due)
	}
	if len(got.Payouts) != 1 || got.Payouts[0].ID != paid.ID || got.Payouts[0].Amount != 2500 || got.Payouts[0].PaidOn != "2026-12-05" {
		t.Errorf("expected the payout of 25,00 € on 2026-12-05 only, the cancelled one left out, got %+v", got.Payouts)
	}
	if len(got.Offered) != 1 || got.Offered[0].Total != 2000 {
		t.Errorf("expected the 20,00 € paid by an offered voucher apart, got %+v", got.Offered)
	}

	// Another guide is owed nothing, and sees nothing of Tom's.
	other := h.CreateUser("other@example.com", "guide")
	h.CreateGuide(other)
	if got := owed(t, h, h.Token(other)); len(got.Due) != 0 || len(got.Payouts) != 0 || len(got.Offered) != 0 {
		t.Errorf("expected nothing for another guide, got %+v", got)
	}
	if response := h.Do(http.MethodGet, "/gift-vouchers/owed", nil, h.Token(h.CreateUser("booker@example.com", "user"))); response.Code != http.StatusForbidden {
		t.Errorf("expected 403 for a user who is no guide, got %d: %s", response.Code, response.Body)
	}
	if response := h.Do(http.MethodGet, "/gift-vouchers/owed", nil, ""); response.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 anonymous, got %d: %s", response.Code, response.Body)
	}
}

func TestOnlyTheCollectorsAndTheAdminsAllowedToManagePaymentsSeeTheDebtsAndRecordPayouts(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	veraToken := collectorToken(h, vera)
	tom := payingGuide(h, "tom@example.com")
	h.PayWithGiftVoucher(rambleOf(h, tom), h.BuyGiftVoucher(vera, 5000))
	val := h.DesignateCollector("val@example.com")
	valToken := collectorToken(h, val)
	payout := expectPaidOut(t, payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-05"}, veraToken))

	guide := h.CreateUser("guide@example.com", "guide")
	h.CreateGuide(guide)
	for name, token := range map[string]string{"a guide who never collected": h.Token(guide), "anonymous": ""} {
		expected := http.StatusForbidden
		if token == "" {
			expected = http.StatusUnauthorized
		}
		for _, response := range []*testharness.Response{
			h.Do(http.MethodGet, "/gift-vouchers/debts", nil, token),
			h.Do(http.MethodGet, "/gift-vouchers/payouts", nil, token),
			payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-05"}, token),
			cancelPayout(h, payout.ID, token),
		} {
			if response.Code != expected {
				t.Errorf("%s: expected %d, got %d: %s", name, expected, response.Code, response.Body)
			}
		}
	}

	if got := payouts(t, h, valToken); len(got) != 0 {
		t.Errorf("expected Val not to see the payouts of Vera, got %+v", got)
	}
	if response := cancelPayout(h, payout.ID, valToken); response.Code != http.StatusNotFound {
		t.Errorf("expected Val not to cancel the payout of Vera, got %d: %s", response.Code, response.Body)
	}

	admin := h.Token(h.CreateUserWithPermissions("treasurer@example.com", "manage:payments"))
	if got := payouts(t, h, admin); len(got) != 1 {
		t.Errorf("expected the admin to see every payout, got %+v", got)
	}
	if response := payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-05"}, admin); response.Code != http.StatusBadRequest {
		t.Errorf("expected the admin to tell the collector paying out, got %d: %s", response.Code, response.Body)
	}
	if response := cancelPayout(h, payout.ID, admin); response.Code != http.StatusOK {
		t.Errorf("expected the admin to cancel the payout, got %d: %s", response.Code, response.Body)
	}
	if got := debts(t, h, admin); len(got.Debts) != 1 || got.Debts[0].CollectorGuideID != vera.ID {
		t.Fatalf("expected the admin to see the debt of Vera to Tom, got %+v", got.Debts)
	}
	expectPaidOut(t, payOut(h, map[string]any{"collector_guide_id": vera.ID, "guide_id": tom.ID, "paid_on": "2026-12-06"}, admin))
}

func TestSimultaneousPayoutsNeverSettleALineTwice(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	token := collectorToken(h, vera)
	tom := payingGuide(h, "tom@example.com")
	h.PayWithGiftVoucher(rambleOf(h, tom), h.BuyGiftVoucher(vera, 5000))

	responses := make([]*testharness.Response, 5)
	var wait sync.WaitGroup
	for i := range responses {
		wait.Add(1)
		go func() {
			defer wait.Done()
			responses[i] = payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-05"}, token)
		}()
	}
	wait.Wait()

	created := 0
	for _, response := range responses {
		switch response.Code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
		default:
			t.Errorf("expected 201 or 409, got %d: %s", response.Code, response.Body)
		}
	}
	if created != 1 || len(payouts(t, h, token)) != 1 {
		t.Errorf("expected a single payout, got %d", created)
	}
}

func TestTheGuideOwedSeesTheCodesOfTheVouchersUsedHiddenButTheirLast4Characters(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	tomUser := h.CreateUser("tom@example.com", "guide")
	tom := h.CreatePayingGuide(tomUser)
	ofTom := rambleOf(h, tom)
	paidOut, stillDue, offered := h.BuyGiftVoucher(vera, 10000), h.BuyGiftVoucher(vera, 10000), h.OfferGiftVoucher(vera, 2000)
	_, paidOutUse := h.PayWithGiftVoucher(ofTom, paidOut)
	h.PayWithGiftVoucher(ofTom, stillDue)
	h.PayWithGiftVoucher(ofTom, offered)
	expectPaidOut(t, payOut(h, map[string]any{"guide_id": tom.ID, "paid_on": "2026-12-05", "use_ids": []uint{paidOutUse}}, collectorToken(h, vera)))

	got := owed(t, h, h.Token(tomUser))

	masked := func(code string) string { return "****-****-****-" + code[len(code)-4:] }
	if len(got.Due) != 1 || len(got.Due[0].Lines) != 1 || got.Due[0].Lines[0].Code != masked(stillDue) {
		t.Errorf("expected the code of the voucher due hidden but its last 4 characters, got %+v", got.Due)
	}
	if len(got.Payouts) != 1 || len(got.Payouts[0].Lines) != 1 || got.Payouts[0].Lines[0].Code != masked(paidOut) {
		t.Errorf("expected the code of the voucher paid out hidden but its last 4 characters, got %+v", got.Payouts)
	}
	if len(got.Offered) != 1 || len(got.Offered[0].Lines) != 1 || got.Offered[0].Lines[0].Code != masked(offered) {
		t.Errorf("expected the code of the offered voucher hidden but its last 4 characters, got %+v", got.Offered)
	}
}
