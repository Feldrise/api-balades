package giftvouchers

import (
	"errors"
	"fmt"

	"feldrise.com/balade/pkg/model"
)

// ErrUnknownCode tells that no voucher has the code.
var ErrUnknownCode = errors.New("no gift voucher has this code")

// Lookup returns what anyone with its code learns of the voucher: amounts,
// expiry and status, nothing of its buyer, message or uses.
func (s *Service) Lookup(code string) (*model.GiftVoucherBalance, error) {
	voucher, err := s.vouchers.FindByCode(NormalizeCode(code))
	if err != nil {
		return nil, fmt.Errorf("failed to find the gift voucher: %w", err)
	}
	if voucher == nil {
		return nil, ErrUnknownCode
	}
	return &model.GiftVoucherBalance{
		Code:          DisplayCode(voucher.Code),
		InitialAmount: voucher.InitialAmount,
		Balance:       voucher.Balance,
		ExpiresAt:     voucher.ExpiresAt,
		Status:        voucher.StatusAt(s.clock.Now()),
	}, nil
}
