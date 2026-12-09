// Package newsletter exposes over HTTP the subscription to the newsletter of
// the showcase site.
package newsletter

import (
	"feldrise.com/balade/config"
	"github.com/go-chi/chi"
)

type Config struct {
	*config.Config
}

func New(configuration *config.Config) *Config {
	return &Config{configuration}
}

func (config *Config) Routes() *chi.Mux {
	router := chi.NewRouter()

	// Public: anyone can subscribe, from the forms of the application.
	router.Post("/subscriptions", config.Subscribe)

	return router
}
