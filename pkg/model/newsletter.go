package model

import (
	"errors"
	"net/http"
	"strings"
)

// ErrInvalidEmail tells that the email to subscribe to the newsletter is missing or invalid.
var ErrInvalidEmail = errors.New("email is not a valid email")

type NewsletterSubscriptionPayload struct {
	// Email is subscribed once confirmed from the email MailPoet sends it.
	Email string `json:"email"`
} // @name NewsletterSubscriptionPayload

func (p *NewsletterSubscriptionPayload) Bind(r *http.Request) error {
	p.Email = strings.TrimSpace(p.Email)
	if !isEmail(p.Email) {
		return ErrInvalidEmail
	}
	return nil
}
