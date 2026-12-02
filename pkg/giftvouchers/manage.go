package giftvouchers

import (
	"errors"
	"fmt"
	"log"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/model"
)

// Errors telling why a gift voucher cannot be offered or cancelled.
var (
	ErrNoCollector      = errors.New("no collector is designated to offer gift vouchers")
	ErrVoucherNotFound  = errors.New("gift voucher not found")
	ErrAlreadyCancelled = errors.New("the gift voucher is cancelled already")
)

// Manager is who manages gift vouchers.
type Manager struct {
	// All tells that the manager sees every voucher: an admin allowed to manage payments.
	All bool
	// GuideID is the guide of the manager who is not an admin, the collector
	// of the vouchers he sees.
	GuideID uint
	// Offers tells whether the manager offers vouchers: an admin, or the current collector.
	Offers bool
}

// Access returns the access of the manager to the vouchers, nothing when nil.
func (m *Manager) Access() model.GiftVoucherAccess {
	if m == nil {
		return model.GiftVoucherAccess{}
	}
	return model.GiftVoucherAccess{Manage: true, Offer: m.Offers}
}

// Sees tells whether the manager sees the voucher.
func (m *Manager) Sees(voucher *dbmodel.GiftVoucher) bool {
	return m.All || voucher.CollectorGuideID == m.GuideID
}

// ManagerOf returns how the user manages gift vouchers, nil when he does not:
// an admin allowed to manage payments manages them all, a collector, current
// or former, those he collected.
func (s *Service) ManagerOf(user *dbmodel.User) (*Manager, error) {
	if user.HasPermission("manage:payments") {
		return &Manager{All: true, Offers: true}, nil
	}
	guide, err := s.guides.FindByUserID(user.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to find the guide of the user: %w", err)
	}
	if guide == nil {
		return nil, nil
	}
	collector, err := s.vouchers.Collector()
	if err != nil {
		return nil, fmt.Errorf("failed to find the collector: %w", err)
	}
	if collector != nil && collector.ID == guide.ID {
		return &Manager{GuideID: guide.ID, Offers: true}, nil
	}
	collected, err := s.vouchers.CollectedBy(guide.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to find the vouchers of the guide: %w", err)
	}
	if !collected {
		return nil, nil
	}
	return &Manager{GuideID: guide.ID}, nil
}

// Offer is what the collector chose for an offered voucher.
type Offer struct {
	Amount          int64 // in cents
	RecipientEmail  string
	BeneficiaryName *string
	Message         *string
	InternalReason  *string
}

// Offer issues a voucher offered by the manager, collected by the current
// collector, and emails it to its recipient with its code and the printable
// voucher, as a voucher bought is. A failure to email it is only logged: the
// voucher is issued.
func (s *Service) Offer(manager *Manager, offer Offer) (*model.GiftVoucher, error) {
	collector, err := s.vouchers.Collector()
	if err != nil {
		return nil, fmt.Errorf("failed to find the collector: %w", err)
	}
	if collector == nil {
		return nil, ErrNoCollector
	}
	code, err := newCode()
	if err != nil {
		return nil, fmt.Errorf("failed to generate a code: %w", err)
	}
	issuedAt := s.clock.Now()
	voucher := &dbmodel.GiftVoucher{
		Code:             code,
		Kind:             dbmodel.GiftVoucherKindOffered,
		InitialAmount:    offer.Amount,
		Balance:          offer.Amount,
		IssuedAt:         issuedAt,
		ExpiresAt:        expiryOf(issuedAt),
		Status:           dbmodel.GiftVoucherStatusActive,
		CollectorGuideID: collector.ID,
		RecipientEmail:   &offer.RecipientEmail,
		InternalReason:   offer.InternalReason,
		BeneficiaryName:  offer.BeneficiaryName,
		Message:          offer.Message,
	}
	if err := s.vouchers.Create(voucher); err != nil {
		return nil, fmt.Errorf("failed to record the offered voucher: %w", err)
	}
	if err := s.vouchers.SendEmailOnce(voucher.ID, s.clock.Now(), s.sendVoucher); err != nil {
		log.Printf("Failed to email the offered gift voucher %d: %v", voucher.ID, err)
	}
	return s.Voucher(manager, voucher.ID)
}

// Voucher returns the voucher, with its uses, as the manager sees it.
func (s *Service) Voucher(manager *Manager, id uint) (*model.GiftVoucher, error) {
	voucher, err := s.vouchers.FindByID(id)
	if err != nil {
		return nil, fmt.Errorf("failed to find the gift voucher: %w", err)
	}
	if voucher == nil || !manager.Sees(voucher) {
		return nil, ErrVoucherNotFound
	}
	vouchers, err := s.toModels([]dbmodel.GiftVoucher{*voucher})
	if err != nil {
		return nil, err
	}
	return &vouchers[0], nil
}

// List is what the manager looks for among the vouchers.
type List struct {
	Search string
	Status string
	Kind   string
}

// List returns the vouchers the manager sees, newest first, with their uses.
func (s *Service) List(manager *Manager, list List) ([]model.GiftVoucher, error) {
	filter := dbmodel.GiftVoucherFilter{Search: list.Search, Status: list.Status, Kind: list.Kind, Now: s.clock.Now()}
	if !manager.All {
		filter.CollectorGuideID = &manager.GuideID
	}
	vouchers, err := s.vouchers.List(filter)
	if err != nil {
		return nil, fmt.Errorf("failed to list the gift vouchers: %w", err)
	}
	return s.toModels(vouchers)
}

// Cancel cancels the voucher the manager sees, with the reason: its balance
// goes to 0, and its uses stay due.
func (s *Service) Cancel(manager *Manager, id uint, reason string) (*model.GiftVoucher, error) {
	if _, err := s.Voucher(manager, id); err != nil {
		return nil, err
	}
	cancelled, err := s.vouchers.Cancel(id, s.clock.Now(), reason)
	if err != nil {
		return nil, fmt.Errorf("failed to cancel the gift voucher: %w", err)
	}
	if !cancelled {
		return nil, ErrAlreadyCancelled
	}
	return s.Voucher(manager, id)
}

func (s *Service) toModels(vouchers []dbmodel.GiftVoucher) ([]model.GiftVoucher, error) {
	var uses []dbmodel.GiftVoucherUse
	for i := range vouchers {
		uses = append(uses, vouchers[i].Uses...)
	}
	reservations, err := s.vouchers.UseReservations(uses)
	if err != nil {
		return nil, fmt.Errorf("failed to find the reservations paid by gift vouchers: %w", err)
	}

	now := s.clock.Now()
	result := make([]model.GiftVoucher, len(vouchers))
	for i := range vouchers {
		voucher := &vouchers[i]
		result[i] = model.GiftVoucher{
			ID:                 voucher.ID,
			Code:               DisplayCode(voucher.Code),
			Kind:               voucher.Kind,
			InitialAmount:      voucher.InitialAmount,
			Balance:            voucher.Balance,
			IssuedAt:           voucher.IssuedAt,
			ExpiresAt:          voucher.ExpiresAt,
			Status:             voucher.StatusAt(now),
			CancelledAt:        voucher.CancelledAt,
			CancellationReason: voucher.CancellationReason,
			CollectorGuideID:   voucher.CollectorGuideID,
			BuyerName:          voucher.BuyerName,
			BuyerEmail:         voucher.BuyerEmail,
			RecipientEmail:     voucher.RecipientEmail,
			InternalReason:     voucher.InternalReason,
			BeneficiaryName:    voucher.BeneficiaryName,
			Message:            voucher.Message,
			Uses:               make([]model.GiftVoucherUseDetail, len(voucher.Uses)),
		}
		for j := range voucher.Uses {
			use := &voucher.Uses[j]
			reservation := reservations[use.ReservationID]
			result[i].Uses[j] = model.GiftVoucherUseDetail{
				ID:               use.ID,
				CreatedAt:        use.CreatedAt,
				ReservationID:    use.ReservationID,
				RambleID:         reservation.RambleID,
				RambleTitle:      reservation.RambleTitle,
				RambleDate:       reservation.RambleDate,
				GuideID:          use.GuideID,
				GuideName:        use.Guide.FirstName + " " + use.Guide.LastName,
				Amount:           use.Amount,
				RecreditedAmount: use.RecreditedAmount,
				NetAmount:        use.NetAmount(),
			}
		}
	}
	return result, nil
}
