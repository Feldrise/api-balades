package giftvoucher

import (
	stderrors "errors"
	"net/http"

	"feldrise.com/balade/pkg/errors"
	"feldrise.com/balade/pkg/giftvouchers"
	"feldrise.com/balade/pkg/model"
	"github.com/go-chi/render"
)

// GetCollector tells who collects the sales of gift vouchers
// @Summary Get the gift voucher collector
// @Description The guide who collects the sales of gift vouchers, null when none is designated (manage:payments)
// @Tags gift-vouchers
// @Produce json
// @Success 200 {object} model.GiftVoucherCollector
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/collector [get]
func (config *Config) GetCollector(w http.ResponseWriter, r *http.Request) {
	guide, err := config.GiftVoucherService.Collector()
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	response := model.GiftVoucherCollector{}
	if guide != nil {
		response.GuideID = &guide.ID
	}
	render.JSON(w, r, response)
}

// SetCollector designates who collects the sales of gift vouchers
// @Summary Designate the gift voucher collector
// @Description Designates the guide, who must have online payment, to collect the sales of gift vouchers, or none with a null guide_id. The vouchers sold so far stay the former collector's (manage:payments)
// @Tags gift-vouchers
// @Accept json
// @Produce json
// @Param payload body model.GiftVoucherCollector true "Collector"
// @Success 200 {object} model.GiftVoucherCollector
// @Failure 400 {object} errors.ErrResponse
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 404 {object} errors.ErrResponse "the guide does not exist"
// @Failure 409 {object} errors.ErrResponse "reason: collector_without_online_payment"
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/collector [put]
func (config *Config) SetCollector(w http.ResponseWriter, r *http.Request) {
	var payload model.GiftVoucherCollector
	if err := render.Decode(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	err := config.GiftVoucherService.DesignateCollector(payload.GuideID)
	switch {
	case stderrors.Is(err, giftvouchers.ErrGuideNotFound):
		render.Render(w, r, errors.ErrNotFound())
		return
	case stderrors.Is(err, giftvouchers.ErrCollectorWithoutOnlinePayment):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "collector_without_online_payment", err.Error()))
		return
	case err != nil:
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	render.JSON(w, r, payload)
}
