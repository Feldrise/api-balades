package router

import (
	"net/http"

	"feldrise.com/balade/config"
	"feldrise.com/balade/pkg/authentication"
	"feldrise.com/balade/pkg/giftvoucher"
	"feldrise.com/balade/pkg/guide"
	apimiddleware "feldrise.com/balade/pkg/middleware"
	"feldrise.com/balade/pkg/newsletter"
	"feldrise.com/balade/pkg/payment"
	"feldrise.com/balade/pkg/ramble"
	"feldrise.com/balade/pkg/reservation"
	"github.com/go-chi/chi"
	"github.com/go-chi/chi/middleware"
	"github.com/go-chi/render"
	"github.com/rs/cors"
)

// New builds the complete HTTP router of the API.
func New(configuration *config.Config) *chi.Mux {
	router := chi.NewRouter()

	router.Use(
		render.SetContentType(render.ContentTypeJSON),
		middleware.Recoverer,
		apimiddleware.MaxBodySize(apimiddleware.DefaultMaxBodySize),
		authentication.Middelware(configuration),
	)

	// We initialize CORS
	router.Use(cors.New(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedHeaders:   []string{"*"},
		AllowCredentials: true,
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE"},
	}).Handler)

	router.Route("/api/v1", func(r chi.Router) {
		r.Mount("/authentication", authentication.New(configuration).Routes())
		r.Mount("/guides", guide.New(configuration).Routes())
		r.Mount("/rambles", ramble.New(configuration).Routes())
		r.Mount("/reservations", reservation.New(configuration).Routes())
		r.Mount("/payments", payment.Routes(configuration))
		r.Mount("/gift-vouchers", giftvoucher.New(configuration).Routes())
		r.Mount("/newsletter", newsletter.New(configuration).Routes())
	})

	fs := http.FileServer(http.Dir(configuration.Constants.DataPath + "/uploads"))
	router.With(cacheFor(uploadsCacheControl)).Handle("/uploads/*", http.StripPrefix("/uploads/", fs))

	return router
}

// uploadsCacheControl lets clients keep an uploaded file for a day. The file
// names stay the same from one upload to the next, hence a short cache rather
// than immutable; the file server still revalidates with Last-Modified.
const uploadsCacheControl = "public, max-age=86400"

// cacheFor sets cacheControl on the successful responses only, so that a file
// missing for now is not remembered as missing.
func cacheFor(cacheControl string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(&cachingWriter{ResponseWriter: w, cacheControl: cacheControl}, r)
		})
	}
}

type cachingWriter struct {
	http.ResponseWriter
	cacheControl string
	wroteHeader  bool
}

func (w *cachingWriter) WriteHeader(code int) {
	if !w.wroteHeader && code < http.StatusBadRequest {
		w.Header().Set("Cache-Control", w.cacheControl)
	}
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *cachingWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}
