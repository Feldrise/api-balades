package giftvoucher

import (
	stderrors "errors"
	"net/http"

	"feldrise.com/balade/pkg/errors"
	"feldrise.com/balade/pkg/giftvouchers"
	"feldrise.com/balade/pkg/model"
	"feldrise.com/balade/pkg/ratelimit"
	"github.com/go-chi/render"
)

// Lookup tells the balance of a gift voucher from its code
// @Summary Look up a gift voucher
// @Description The initial amount, balance, expiry and status (active, expired, exhausted, cancelled) of the gift voucher of the code, whatever its case, spaces and dashes (public)
// @Tags gift-vouchers
// @Accept json
// @Produce json
// @Param payload body model.GiftVoucherLookupPayload true "Code"
// @Success 200 {object} model.GiftVoucherBalance
// @Failure 400 {object} errors.ErrResponse
// @Failure 404 {object} errors.ErrResponse "reason: gift_voucher_unknown"
// @Failure 429 {object} errors.ErrResponse "reason: too_many_attempts (too many unknown codes tried from the address lately)"
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/lookup [post]
func (config *Config) Lookup(w http.ResponseWriter, r *http.Request) {
	var payload model.GiftVoucherLookupPayload
	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	attempts := "ip:" + ratelimit.ClientIP(r)
	if config.GiftVoucherAttempts.Blocked(attempts) {
		render.Render(w, r, tooManyAttempts())
		return
	}

	balance, err := config.GiftVoucherService.Lookup(payload.Code)
	switch {
	case stderrors.Is(err, giftvouchers.ErrUnknownCode):
		config.GiftVoucherAttempts.RecordFailure(attempts)
		render.Render(w, r, errors.ErrBusiness(http.StatusNotFound, "gift_voucher_unknown", err.Error()))
		return
	case err != nil:
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	render.JSON(w, r, balance)
}

// tooManyAttempts refuses a client who tried too many unknown codes lately.
func tooManyAttempts() render.Renderer {
	return errors.ErrBusiness(http.StatusTooManyRequests, "too_many_attempts", "too many unknown codes were tried lately, try again later")
}
