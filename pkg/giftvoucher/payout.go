package giftvoucher

import (
	stderrors "errors"
	"net/http"

	"feldrise.com/balade/pkg/authentication"
	"feldrise.com/balade/pkg/errors"
	"feldrise.com/balade/pkg/giftvouchers"
	"feldrise.com/balade/pkg/model"
	"github.com/go-chi/render"
)

// GetDebts returns what the collectors owe the guides
// @Summary Get what the collectors owe the guides
// @Description What the user, a collector current or former, owes each guide (every collector for an admin allowed to manage payments): the net uses of bought vouchers on the rambles of guides other than their collector, not settled by a payout, and the recredits of uses already settled, negative. Apart, never owed, the uses of offered vouchers on the rambles of other guides
// @Tags gift-vouchers
// @Produce json
// @Success 200 {object} model.GiftVoucherDebts
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/debts [get]
func (config *Config) GetDebts(w http.ResponseWriter, r *http.Request) {
	manager, ok := config.manager(w, r)
	if !ok {
		return
	}
	debts, err := config.GiftVoucherService.Debts(manager)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	render.JSON(w, r, debts)
}

// PayOut records a payout
// @Summary Record a payout
// @Description Records the transfer, made outside the platform, from the collector to a guide, which settles the lines chosen of what the collector owes him, every one when none is: the uses due, with their recredits, and the adjustments, deducted. The lines must amount to more than 0 (a collector current or former, for his own debts, or an admin allowed to manage payments, for the collector given)
// @Tags gift-vouchers
// @Accept json
// @Produce json
// @Param payload body model.GiftVoucherPayoutPayload true "Payout"
// @Success 201 {object} model.GiftVoucherPayout
// @Failure 400 {object} errors.ErrResponse
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 409 {object} errors.ErrResponse "reason: payout_line_unavailable, payout_not_positive"
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/payouts [post]
func (config *Config) PayOut(w http.ResponseWriter, r *http.Request) {
	manager, ok := config.manager(w, r)
	if !ok {
		return
	}
	var payload model.GiftVoucherPayoutPayload
	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	payout, err := config.GiftVoucherService.PayOut(manager, giftvouchers.Payout{
		CollectorGuideID: payload.CollectorGuideID,
		GuideID:          payload.GuideID,
		PaidOn:           payload.Day,
		UseIDs:           payload.UseIDs,
		AdjustmentIDs:    payload.AdjustmentIDs,
	})
	if err != nil {
		renderPayoutError(w, r, err)
		return
	}
	render.Status(r, http.StatusCreated)
	render.JSON(w, r, payout)
}

func renderPayoutError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case stderrors.Is(err, giftvouchers.ErrPayoutNotFound):
		render.Render(w, r, errors.ErrNotFound())
	case stderrors.Is(err, giftvouchers.ErrPayoutCollectorRequired):
		render.Render(w, r, errors.ErrInvalidRequest(err))
	case stderrors.Is(err, giftvouchers.ErrPayoutOfAnotherCollector):
		render.Render(w, r, errors.ErrForbidden(err.Error()))
	case stderrors.Is(err, giftvouchers.ErrPayoutLineUnavailable):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "payout_line_unavailable", err.Error()))
	case stderrors.Is(err, giftvouchers.ErrPayoutNotPositive):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "payout_not_positive", err.Error()))
	case stderrors.Is(err, giftvouchers.ErrPayoutCancelled):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "payout_cancelled", err.Error()))
	default:
		render.Render(w, r, errors.ErrServerError(err))
	}
}

// ListPayouts lists the payouts
// @Summary List the payouts
// @Description The payouts of the user, a collector current or former (of every collector for an admin allowed to manage payments), cancelled ones included, latest first, with the lines they settle
// @Tags gift-vouchers
// @Produce json
// @Success 200 {array} model.GiftVoucherPayout
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/payouts [get]
func (config *Config) ListPayouts(w http.ResponseWriter, r *http.Request) {
	manager, ok := config.manager(w, r)
	if !ok {
		return
	}
	payouts, err := config.GiftVoucherService.Payouts(manager)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	render.JSON(w, r, payouts)
}

// CancelPayout cancels a payout
// @Summary Cancel a payout
// @Description Cancels a payout recorded by mistake: the lines it settled are due again (its collector, or an admin allowed to manage payments)
// @Tags gift-vouchers
// @Produce json
// @Param id path int true "Payout ID"
// @Success 200 {object} model.GiftVoucherPayout
// @Failure 400 {object} errors.ErrResponse
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 404 {object} errors.ErrResponse
// @Failure 409 {object} errors.ErrResponse "reason: payout_cancelled"
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/payouts/{id}/cancel [post]
func (config *Config) CancelPayout(w http.ResponseWriter, r *http.Request) {
	manager, ok := config.manager(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	payout, err := config.GiftVoucherService.CancelPayout(manager, id)
	if err != nil {
		renderPayoutError(w, r, err)
		return
	}
	render.JSON(w, r, payout)
}

// GetOwed returns what the guide is owed
// @Summary Get what the guide is owed for the gift vouchers
// @Description What the collectors owe the guide of the user for the bought vouchers used on his rambles, not settled yet (negative when recredits of uses settled outweigh), the payouts made to him, not cancelled, and apart what offered vouchers paid him, never owed. The codes of the vouchers are hidden but their last 4 characters
// @Tags gift-vouchers
// @Produce json
// @Success 200 {object} model.GiftVoucherOwed
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/owed [get]
func (config *Config) GetOwed(w http.ResponseWriter, r *http.Request) {
	owed, err := config.GiftVoucherService.Owed(authentication.ForContext(r.Context()))
	if stderrors.Is(err, giftvouchers.ErrNotAGuide) {
		render.Render(w, r, errors.ErrForbidden(err.Error()))
		return
	}
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	render.JSON(w, r, owed)
}
