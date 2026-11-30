package giftvoucher

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"strconv"

	"feldrise.com/balade/pkg/authentication"
	"feldrise.com/balade/pkg/errors"
	"feldrise.com/balade/pkg/giftvouchers"
	"feldrise.com/balade/pkg/model"
	"github.com/go-chi/chi"
	"github.com/go-chi/render"
)

// GetAccess tells what the user can do with the gift vouchers
// @Summary Get the access of the user to the gift vouchers
// @Description Whether the user sees and cancels gift vouchers (an admin allowed to manage payments: all of them; a collector, current or former: those he collected) and offers some (an admin allowed to manage payments, or the current collector)
// @Tags gift-vouchers
// @Produce json
// @Success 200 {object} model.GiftVoucherAccess
// @Failure 401 {object} errors.ErrResponse
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/access [get]
func (config *Config) GetAccess(w http.ResponseWriter, r *http.Request) {
	manager, err := config.GiftVoucherService.ManagerOf(authentication.ForContext(r.Context()))
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	render.JSON(w, r, manager.Access())
}

// manager returns how the user of the request manages gift vouchers, and
// renders the error when he does not.
func (config *Config) manager(w http.ResponseWriter, r *http.Request) (*giftvouchers.Manager, bool) {
	manager, err := config.GiftVoucherService.ManagerOf(authentication.ForContext(r.Context()))
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return nil, false
	}
	if manager == nil {
		render.Render(w, r, errors.ErrForbidden("only the collectors of gift vouchers and the admins allowed to manage payments manage them"))
		return nil, false
	}
	return manager, true
}

// List lists the gift vouchers
// @Summary List the gift vouchers
// @Description The gift vouchers the user collected, every one for an admin allowed to manage payments, newest first, with their uses
// @Tags gift-vouchers
// @Produce json
// @Param search query string false "Part of the code (whatever its case and dashes), of the email of the buyer or of the recipient"
// @Param status query string false "active, expired, exhausted or cancelled"
// @Param kind query string false "purchased or offered"
// @Success 200 {array} model.GiftVoucher
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers [get]
func (config *Config) List(w http.ResponseWriter, r *http.Request) {
	manager, ok := config.manager(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	vouchers, err := config.GiftVoucherService.List(manager, giftvouchers.List{
		Search: query.Get("search"),
		Status: query.Get("status"),
		Kind:   query.Get("kind"),
	})
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	render.JSON(w, r, vouchers)
}

// Get returns a gift voucher
// @Summary Get a gift voucher
// @Description The gift voucher, with its uses, to its collector or to an admin allowed to manage payments
// @Tags gift-vouchers
// @Produce json
// @Param id path int true "Gift voucher ID"
// @Success 200 {object} model.GiftVoucher
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 404 {object} errors.ErrResponse
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/{id} [get]
func (config *Config) Get(w http.ResponseWriter, r *http.Request) {
	manager, ok := config.manager(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	voucher, err := config.GiftVoucherService.Voucher(manager, id)
	if err != nil {
		renderManageError(w, r, err)
		return
	}
	render.JSON(w, r, voucher)
}

// Offer offers a gift voucher
// @Summary Offer a gift voucher
// @Description Issues a gift voucher of any amount, collected by the current collector, without payment, and emails it with its code and the printable voucher to its recipient, as a bought one (current collector, or admin allowed to manage payments)
// @Tags gift-vouchers
// @Accept json
// @Produce json
// @Param payload body model.GiftVoucherOfferPayload true "Offered voucher"
// @Success 201 {object} model.GiftVoucher
// @Failure 400 {object} errors.ErrResponse
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 409 {object} errors.ErrResponse "reason: no_collector"
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/offered [post]
func (config *Config) Offer(w http.ResponseWriter, r *http.Request) {
	manager, ok := config.manager(w, r)
	if !ok {
		return
	}
	if !manager.Offers {
		render.Render(w, r, errors.ErrForbidden("only the current collector and the admins allowed to manage payments offer gift vouchers"))
		return
	}
	var payload model.GiftVoucherOfferPayload
	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	voucher, err := config.GiftVoucherService.Offer(manager, giftvouchers.Offer{
		Amount:          payload.Amount,
		RecipientEmail:  payload.RecipientEmail,
		BeneficiaryName: payload.BeneficiaryName,
		Message:         payload.Message,
		InternalReason:  payload.InternalReason,
	})
	if err != nil {
		renderManageError(w, r, err)
		return
	}
	render.Status(r, http.StatusCreated)
	render.JSON(w, r, voucher)
}

// Cancel cancels a gift voucher
// @Summary Cancel a gift voucher
// @Description Cancels the gift voucher with the reason: its balance goes to 0 and it can no longer be used nor recredited. Its uses stay due (its collector, or admin allowed to manage payments)
// @Tags gift-vouchers
// @Accept json
// @Produce json
// @Param id path int true "Gift voucher ID"
// @Param payload body model.GiftVoucherCancelPayload true "Reason"
// @Success 200 {object} model.GiftVoucher
// @Failure 400 {object} errors.ErrResponse
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 404 {object} errors.ErrResponse
// @Failure 409 {object} errors.ErrResponse "reason: gift_voucher_cancelled"
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/{id}/cancel [post]
func (config *Config) Cancel(w http.ResponseWriter, r *http.Request) {
	manager, ok := config.manager(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	var payload model.GiftVoucherCancelPayload
	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	voucher, err := config.GiftVoucherService.Cancel(manager, id, payload.Reason)
	if err != nil {
		renderManageError(w, r, err)
		return
	}
	render.JSON(w, r, voucher)
}

func renderManageError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case stderrors.Is(err, giftvouchers.ErrVoucherNotFound):
		render.Render(w, r, errors.ErrNotFound())
	case stderrors.Is(err, giftvouchers.ErrAlreadyCancelled):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "gift_voucher_cancelled", err.Error()))
	case stderrors.Is(err, giftvouchers.ErrNoCollector):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "no_collector", err.Error()))
	default:
		render.Render(w, r, errors.ErrServerError(err))
	}
}

func parseID(w http.ResponseWriter, r *http.Request) (uint, bool) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(fmt.Errorf("invalid id")))
		return 0, false
	}
	return uint(id), true
}
