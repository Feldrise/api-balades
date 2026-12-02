package giftvouchers

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/model"
)

func guideName(guide *dbmodel.Guide) string {
	return guide.FirstName + " " + guide.LastName
}

// lines is what is owed to guides, line by line, before the reservations of
// the uses are known.
type lines struct {
	entries []line
}

type line struct {
	use  *dbmodel.GiftVoucherUse
	line model.GiftVoucherDebtLine
}

func (l *lines) add(use *dbmodel.GiftVoucherUse, debtLine model.GiftVoucherDebtLine) {
	debtLine.UseID = use.ID
	debtLine.Code = DisplayCode(use.GiftVoucher.Code)
	l.entries = append(l.entries, line{use, debtLine})
}

// dueAmount is what the use, due, is owed: its amount minus its recredits not
// settled apart by a payout.
func dueAmount(use *dbmodel.GiftVoucherUse) int64 {
	amount := use.Amount
	for _, recredit := range use.Recredits {
		if recredit.PayoutID == nil {
			amount -= recredit.Amount
		}
	}
	return amount
}

// addDue adds what the uses of bought vouchers owe and have not settled: a
// use due, for its amount net of the recredits not settled apart, and each
// recredit of a use settled, not settled yet, as a negative adjustment.
func (l *lines) addDue(uses []dbmodel.GiftVoucherUse) {
	for i := range uses {
		use := &uses[i]
		if use.PayoutID == nil {
			if amount := dueAmount(use); amount > 0 {
				l.add(use, model.GiftVoucherDebtLine{Kind: model.GiftVoucherDebtLineUse, ID: use.ID, CreatedAt: use.CreatedAt, Amount: amount})
			}
			continue
		}
		for _, recredit := range use.Recredits {
			if recredit.PayoutID == nil {
				l.add(use, adjustment(&recredit))
			}
		}
	}
}

func adjustment(recredit *dbmodel.GiftVoucherRecredit) model.GiftVoucherDebtLine {
	return model.GiftVoucherDebtLine{Kind: model.GiftVoucherDebtLineAdjustment, ID: recredit.ID, CreatedAt: recredit.CreatedAt, Amount: -recredit.Amount}
}

// addNet adds the uses of offered vouchers, for their net amount.
func (l *lines) addNet(uses []dbmodel.GiftVoucherUse) {
	for i := range uses {
		use := &uses[i]
		if amount := use.NetAmount(); amount > 0 {
			l.add(use, model.GiftVoucherDebtLine{Kind: model.GiftVoucherDebtLineUse, ID: use.ID, CreatedAt: use.CreatedAt, Amount: amount})
		}
	}
}

// withReservations returns the lines with the reservation and ramble of their use.
func (s *Service) withReservations(l *lines) ([]line, error) {
	uses := make([]dbmodel.GiftVoucherUse, len(l.entries))
	for i := range l.entries {
		uses[i] = *l.entries[i].use
	}
	reservations, err := s.vouchers.UseReservations(uses)
	if err != nil {
		return nil, fmt.Errorf("failed to find the reservations paid by gift vouchers: %w", err)
	}
	for i := range l.entries {
		entry := &l.entries[i]
		reservation := reservations[entry.use.ReservationID]
		entry.line.ReservationID = entry.use.ReservationID
		entry.line.RambleID = reservation.RambleID
		entry.line.RambleTitle = reservation.RambleTitle
		entry.line.RambleDate = reservation.RambleDate
	}
	return l.entries, nil
}

// balances groups the lines by collector and guide, by name of the guide.
func (s *Service) balances(l *lines) ([]model.GiftVoucherGuideBalance, error) {
	entries, err := s.withReservations(l)
	if err != nil {
		return nil, err
	}
	type key struct{ collector, guide uint }
	byKey := map[key]*model.GiftVoucherGuideBalance{}
	var keys []key
	for _, entry := range entries {
		voucher := &entry.use.GiftVoucher
		k := key{voucher.CollectorGuideID, entry.use.GuideID}
		balance, ok := byKey[k]
		if !ok {
			balance = &model.GiftVoucherGuideBalance{
				CollectorGuideID: voucher.CollectorGuideID,
				CollectorName:    guideName(&voucher.CollectorGuide),
				GuideID:          entry.use.GuideID,
				GuideName:        guideName(&entry.use.Guide),
				Lines:            []model.GiftVoucherDebtLine{},
			}
			byKey[k] = balance
			keys = append(keys, k)
		}
		balance.Total += entry.line.Amount
		balance.Lines = append(balance.Lines, entry.line)
	}

	result := make([]model.GiftVoucherGuideBalance, len(keys))
	for i, k := range keys {
		result[i] = *byKey[k]
	}
	slices.SortStableFunc(result, func(a, b model.GiftVoucherGuideBalance) int {
		return cmp.Or(cmp.Compare(a.GuideName, b.GuideName), cmp.Compare(a.GuideID, b.GuideID), cmp.Compare(a.CollectorGuideID, b.CollectorGuideID))
	})
	for i := range result {
		slices.SortStableFunc(result[i].Lines, func(a, b model.GiftVoucherDebtLine) int {
			return a.CreatedAt.Compare(b.CreatedAt)
		})
	}
	return result, nil
}

// owed returns the balances of the uses of the filter: what is due for bought
// vouchers, and what offered vouchers paid.
func (s *Service) owed(filter dbmodel.OwedUseFilter) (due []model.GiftVoucherGuideBalance, offered []model.GiftVoucherGuideBalance, err error) {
	filter.Kind, filter.Unsettled = dbmodel.GiftVoucherKindPurchased, true
	bought, err := s.vouchers.OwedUses(filter)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to find the uses of bought vouchers: %w", err)
	}
	filter.Kind, filter.Unsettled = dbmodel.GiftVoucherKindOffered, false
	given, err := s.vouchers.OwedUses(filter)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to find the uses of offered vouchers: %w", err)
	}

	var dueLines, offeredLines lines
	dueLines.addDue(bought)
	offeredLines.addNet(given)
	if due, err = s.balances(&dueLines); err != nil {
		return nil, nil, err
	}
	if offered, err = s.balances(&offeredLines); err != nil {
		return nil, nil, err
	}
	return due, offered, nil
}

// Debts returns what the collectors the manager sees owe each guide, and apart
// what offered vouchers paid the guides.
func (s *Service) Debts(manager *Manager) (*model.GiftVoucherDebts, error) {
	var filter dbmodel.OwedUseFilter
	if !manager.All {
		filter.CollectorGuideID = &manager.GuideID
	}
	due, offered, err := s.owed(filter)
	if err != nil {
		return nil, err
	}
	return &model.GiftVoucherDebts{Debts: due, Offered: offered}, nil
}

// Errors telling why a payout cannot be recorded or cancelled.
var (
	ErrPayoutNotFound           = errors.New("payout not found")
	ErrPayoutCollectorRequired  = errors.New("collector_guide_id is required: the collector who pays out")
	ErrPayoutOfAnotherCollector = errors.New("a collector records his own payouts only")
	ErrPayoutLineUnavailable    = errors.New("a line is not owed by the collector to the guide, or is settled already")
	ErrPayoutNotPositive        = errors.New("the lines settled by a payout must amount to more than 0")
	ErrPayoutCancelled          = errors.New("the payout is cancelled already")
)

// Payout is what the collector paid out to a guide.
type Payout struct {
	// CollectorGuideID is the collector who pays out, the manager himself when nil.
	CollectorGuideID *uint
	GuideID          uint
	PaidOn           time.Time
	// UseIDs and AdjustmentIDs are the lines settled: every line owed to the
	// guide when both are nil.
	UseIDs        []uint
	AdjustmentIDs []uint
}

// collectorOf returns the collector the manager pays out for.
func (m *Manager) collectorOf(requested *uint) (uint, error) {
	if m.All {
		if requested == nil {
			return 0, ErrPayoutCollectorRequired
		}
		return *requested, nil
	}
	if requested != nil && *requested != m.GuideID {
		return 0, ErrPayoutOfAnotherCollector
	}
	return m.GuideID, nil
}

// owes tells whether the use of a voucher bought from the collector is owed
// to the guide.
func owes(use *dbmodel.GiftVoucherUse, collectorID uint, guideID uint) bool {
	return use.GiftVoucher.Kind == dbmodel.GiftVoucherKindPurchased &&
		use.GiftVoucher.CollectorGuideID == collectorID &&
		use.GuideID == guideID && guideID != collectorID
}

// PayOut records the payout from the collector to the guide, which settles
// the lines chosen, every line owed when none is: the uses due, with their
// recredits not settled apart, and the adjustments. The lines must amount to
// more than 0, the adjustments deducted.
func (s *Service) PayOut(manager *Manager, payout Payout) (*model.GiftVoucherPayout, error) {
	collectorID, err := manager.collectorOf(payout.CollectorGuideID)
	if err != nil {
		return nil, err
	}
	useIDs, adjustmentIDs := payout.UseIDs, payout.AdjustmentIDs
	if useIDs == nil && adjustmentIDs == nil {
		uses, err := s.vouchers.OwedUses(dbmodel.OwedUseFilter{
			Kind: dbmodel.GiftVoucherKindPurchased, CollectorGuideID: &collectorID, GuideID: &payout.GuideID, Unsettled: true,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to find the uses owed: %w", err)
		}
		var owed lines
		owed.addDue(uses)
		for _, entry := range owed.entries {
			if entry.line.Kind == model.GiftVoucherDebtLineUse {
				useIDs = append(useIDs, entry.line.ID)
			} else {
				adjustmentIDs = append(adjustmentIDs, entry.line.ID)
			}
		}
	}

	record := &dbmodel.GiftVoucherPayout{CollectorGuideID: collectorID, GuideID: payout.GuideID, PaidOn: payout.PaidOn}
	err = s.vouchers.CreatePayout(record, useIDs, adjustmentIDs, func(uses []dbmodel.GiftVoucherUse, recredits []dbmodel.GiftVoucherRecredit) ([]dbmodel.GiftVoucherPayoutLine, error) {
		var amount int64
		var settled []dbmodel.GiftVoucherPayoutLine
		for i := range uses {
			use := &uses[i]
			if use.PayoutID != nil || !owes(use, collectorID, payout.GuideID) {
				return nil, ErrPayoutLineUnavailable
			}
			amount += dueAmount(use)
			settled = append(settled, dbmodel.GiftVoucherPayoutLine{GiftVoucherUseID: use.ID, Amount: dueAmount(use)})
		}
		for i := range recredits {
			recredit := &recredits[i]
			if recredit.PayoutID != nil || recredit.GiftVoucherUse.PayoutID == nil || !owes(&recredit.GiftVoucherUse, collectorID, payout.GuideID) {
				return nil, ErrPayoutLineUnavailable
			}
			amount -= recredit.Amount
			settled = append(settled, dbmodel.GiftVoucherPayoutLine{GiftVoucherUseID: recredit.GiftVoucherUseID, GiftVoucherRecreditID: &recredit.ID, Amount: -recredit.Amount})
		}
		if amount <= 0 {
			return nil, ErrPayoutNotPositive
		}
		return settled, nil
	})
	if errors.Is(err, dbmodel.ErrPayoutLinesChanged) {
		return nil, ErrPayoutLineUnavailable
	}
	if err != nil {
		if errors.Is(err, ErrPayoutLineUnavailable) || errors.Is(err, ErrPayoutNotPositive) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to record the payout: %w", err)
	}
	return s.Payout(manager, record.ID)
}

// Payout returns the payout, with the lines it settles, as the manager sees it.
func (s *Service) Payout(manager *Manager, id uint) (*model.GiftVoucherPayout, error) {
	payout, err := s.vouchers.FindPayout(id)
	if err != nil {
		return nil, fmt.Errorf("failed to find the payout: %w", err)
	}
	if payout == nil || !(manager.All || payout.CollectorGuideID == manager.GuideID) {
		return nil, ErrPayoutNotFound
	}
	payouts, err := s.payoutModels([]dbmodel.GiftVoucherPayout{*payout})
	if err != nil {
		return nil, err
	}
	return &payouts[0], nil
}

// payoutModels returns the payouts with the lines they settled, each for its
// amount then, cancelled payouts included.
func (s *Service) payoutModels(payouts []dbmodel.GiftVoucherPayout) ([]model.GiftVoucherPayout, error) {
	ids := make([]uint, len(payouts))
	for i := range payouts {
		ids[i] = payouts[i].ID
	}
	payoutLines, err := s.vouchers.PayoutLines(ids)
	if err != nil {
		return nil, fmt.Errorf("failed to find the lines of the payouts: %w", err)
	}

	settled := map[uint]*lines{}
	for i := range payoutLines {
		payoutLine := &payoutLines[i]
		if settled[payoutLine.GiftVoucherPayoutID] == nil {
			settled[payoutLine.GiftVoucherPayoutID] = &lines{}
		}
		debtLine := model.GiftVoucherDebtLine{Kind: model.GiftVoucherDebtLineUse, ID: payoutLine.GiftVoucherUseID, CreatedAt: payoutLine.GiftVoucherUse.CreatedAt}
		if recredit := payoutLine.GiftVoucherRecredit; recredit != nil {
			debtLine = adjustment(recredit)
		}
		debtLine.Amount = payoutLine.Amount
		settled[payoutLine.GiftVoucherPayoutID].add(&payoutLine.GiftVoucherUse, debtLine)
	}

	result := make([]model.GiftVoucherPayout, len(payouts))
	for i := range payouts {
		payout := &payouts[i]
		result[i] = model.GiftVoucherPayout{
			ID:               payout.ID,
			CreatedAt:        payout.CreatedAt,
			CollectorGuideID: payout.CollectorGuideID,
			CollectorName:    guideName(&payout.CollectorGuide),
			GuideID:          payout.GuideID,
			GuideName:        guideName(&payout.Guide),
			PaidOn:           payout.PaidOn.Format(time.DateOnly),
			Amount:           payout.Amount,
			CancelledAt:      payout.CancelledAt,
			Lines:            []model.GiftVoucherDebtLine{},
		}
		if l := settled[payout.ID]; l != nil {
			entries, err := s.withReservations(l)
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				result[i].Lines = append(result[i].Lines, entry.line)
			}
			slices.SortStableFunc(result[i].Lines, func(a, b model.GiftVoucherDebtLine) int {
				return a.CreatedAt.Compare(b.CreatedAt)
			})
		}
	}
	return result, nil
}

// CancelPayout cancels the payout the manager sees: the lines it settled are
// due again.
func (s *Service) CancelPayout(manager *Manager, id uint) (*model.GiftVoucherPayout, error) {
	if _, err := s.Payout(manager, id); err != nil {
		return nil, err
	}
	cancelled, err := s.vouchers.CancelPayout(id, s.clock.Now())
	if err != nil {
		return nil, fmt.Errorf("failed to cancel the payout: %w", err)
	}
	if !cancelled {
		return nil, ErrPayoutCancelled
	}
	return s.Payout(manager, id)
}

// Payouts returns the payouts of the collectors the manager sees, cancelled
// ones included, latest first.
func (s *Service) Payouts(manager *Manager) ([]model.GiftVoucherPayout, error) {
	var filter dbmodel.PayoutFilter
	if !manager.All {
		filter.CollectorGuideID = &manager.GuideID
	}
	payouts, err := s.vouchers.ListPayouts(filter)
	if err != nil {
		return nil, fmt.Errorf("failed to list the payouts: %w", err)
	}
	return s.payoutModels(payouts)
}

// ErrNotAGuide tells that the user is no guide: nothing is owed to him.
var ErrNotAGuide = errors.New("only the guides are owed for the gift vouchers used on their rambles")

// Owed returns what the guide of the user is owed for the bought vouchers
// used on his rambles, the payouts made to him, and apart what offered
// vouchers paid him.
func (s *Service) Owed(user *dbmodel.User) (*model.GiftVoucherOwed, error) {
	guide, err := s.guides.FindByUserID(user.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to find the guide of the user: %w", err)
	}
	if guide == nil {
		return nil, ErrNotAGuide
	}
	due, offered, err := s.owed(dbmodel.OwedUseFilter{GuideID: &guide.ID})
	if err != nil {
		return nil, err
	}
	payouts, err := s.vouchers.ListPayouts(dbmodel.PayoutFilter{GuideID: &guide.ID, Active: true})
	if err != nil {
		return nil, fmt.Errorf("failed to list the payouts: %w", err)
	}
	paid, err := s.payoutModels(payouts)
	if err != nil {
		return nil, err
	}
	// The guide owed is no holder of the vouchers: he must not spend them.
	for i := range due {
		hideCodes(due[i].Lines)
	}
	for i := range paid {
		hideCodes(paid[i].Lines)
	}
	for i := range offered {
		hideCodes(offered[i].Lines)
	}
	return &model.GiftVoucherOwed{Due: due, Payouts: paid, Offered: offered}, nil
}

// hideCodes hides the codes of the lines but their last 4 characters.
func hideCodes(lines []model.GiftVoucherDebtLine) {
	for i := range lines {
		lines[i].Code = dbmodel.MaskedCode(NormalizeCode(lines[i].Code))
	}
}
