// Package newsletter subscribes people to the newsletter of the showcase site
// baladeecologique.com, written by hand in MailPoet. The API keeps no list of
// subscribers: it hands each email to the balade-newsletter WordPress plugin,
// and MailPoet asks for the confirmation and handles the unsubscriptions.
package newsletter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// SecretHeader carries the secret shared with the WordPress plugin.
const SecretHeader = "X-Balade-Newsletter-Secret"

// ErrDisabled tells that the newsletter is not configured.
var ErrDisabled = errors.New("the newsletter is not configured")

// NewsletterService subscribes emails to the newsletter.
type NewsletterService interface {
	// Subscribe asks MailPoet to subscribe the email, which then receives the
	// confirmation email. An email subscribed already is no error. It fails
	// with ErrDisabled when the newsletter is not configured.
	Subscribe(ctx context.Context, email string) error
}

// Settings tell where the WordPress plugin is.
type Settings struct {
	// URL is the REST route of the plugin, such as
	// https://baladeecologique.com/wp-json/balade-newsletter/v1/subscriptions.
	URL string
	// Secret is shared with the plugin, which refuses the calls without it.
	Secret string
}

// NewNewsletterService returns the service calling the plugin, disabled when
// the settings are incomplete.
func NewNewsletterService(settings Settings) NewsletterService {
	if settings.URL == "" || settings.Secret == "" {
		return disabledService{}
	}
	return &pluginService{settings: settings, client: &http.Client{Timeout: 10 * time.Second}}
}

type disabledService struct{}

func (disabledService) Subscribe(ctx context.Context, email string) error {
	return ErrDisabled
}

type pluginService struct {
	settings Settings
	client   *http.Client
}

func (s *pluginService) Subscribe(ctx context.Context, email string) error {
	body, err := json.Marshal(map[string]string{"email": email})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.settings.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to build the request to the newsletter plugin: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(SecretHeader, s.settings.Secret)

	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("failed to reach the newsletter plugin: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		answer, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("the newsletter plugin answered %d: %s", response.StatusCode, answer)
	}
	return nil
}
