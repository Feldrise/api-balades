package newsletter

import (
	"context"
	stderrors "errors"
	"log"
	"net/http"
	"time"

	"feldrise.com/balade/pkg/errors"
	"feldrise.com/balade/pkg/model"
	"feldrise.com/balade/pkg/notifications/newsletter"
	"feldrise.com/balade/pkg/ratelimit"
	"github.com/go-chi/render"
)

// Subscribe subscribes an email to the newsletter
// @Summary Subscribe to the newsletter
// @Description Hands the email to MailPoet, on the showcase site, which emails it a confirmation before subscribing it. An email subscribed already is no error (public)
// @Tags newsletter
// @Accept json
// @Produce json
// @Param payload body model.NewsletterSubscriptionPayload true "Subscription"
// @Success 202
// @Failure 400 {object} errors.ErrResponse "reason: invalid_email"
// @Failure 429 {object} errors.ErrResponse "reason: too_many_attempts (too many subscriptions from the address lately)"
// @Failure 503 {object} errors.ErrResponse "reason: newsletter_unavailable (not configured, or the showcase site failed)"
// @Router /newsletter/subscriptions [post]
func (config *Config) Subscribe(w http.ResponseWriter, r *http.Request) {
	var payload model.NewsletterSubscriptionPayload
	err := render.Bind(r, &payload)
	switch {
	case stderrors.Is(err, model.ErrInvalidEmail):
		render.Render(w, r, errors.ErrBusiness(http.StatusBadRequest, "invalid_email", err.Error()))
		return
	case err != nil:
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	client := "ip:" + ratelimit.ClientIP(r)
	if config.NewsletterSubscriptions.Blocked(client) {
		render.Render(w, r, errors.ErrBusiness(http.StatusTooManyRequests, "too_many_attempts", "too many subscriptions were made lately, try again later"))
		return
	}
	// Every subscription handed to MailPoet counts, whether it succeeds or not:
	// each may send a confirmation email.
	config.NewsletterSubscriptions.RecordFailure(client)

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := config.NewsletterService.Subscribe(ctx, payload.Email); err != nil {
		if !stderrors.Is(err, newsletter.ErrDisabled) {
			log.Printf("Error subscribing to the newsletter: %s", err)
		}
		render.Render(w, r, errors.ErrBusiness(http.StatusServiceUnavailable, "newsletter_unavailable", "the newsletter is unavailable, try again later"))
		return
	}

	w.WriteHeader(http.StatusAccepted)
}
