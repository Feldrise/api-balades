// Package giftvoucher exposes the gift vouchers over HTTP.
package giftvoucher

import (
	"feldrise.com/balade/config"
	"feldrise.com/balade/pkg/authentication"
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

	// Public: gift vouchers are bought without account.
	router.Get("/availability", config.GetAvailability)
	router.Post("/purchases", config.Purchase)
	router.Post("/lookup", config.Lookup)

	router.Group(func(r chi.Router) {
		r.Use(authentication.RequirePermission("manage:payments"))
		r.Get("/collector", config.GetCollector)
		r.Put("/collector", config.SetCollector)
	})

	// For the collectors, current or former, and the admins allowed to manage
	// payments; what a guide is owed, for every guide.
	router.Group(func(r chi.Router) {
		r.Use(authentication.RequireAuthentication())
		r.Get("/access", config.GetAccess)
		r.Get("/", config.List)
		r.Post("/offered", config.Offer)
		r.Get("/debts", config.GetDebts)
		r.Get("/owed", config.GetOwed)
		r.Get("/payouts", config.ListPayouts)
		r.Post("/payouts", config.PayOut)
		r.Post("/payouts/{id}/cancel", config.CancelPayout)
		r.Get("/{id}", config.Get)
		r.Post("/{id}/cancel", config.Cancel)
	})

	return router
}
