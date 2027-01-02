package main

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/config"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	appmiddleware "github.com/i-got-this-faa/fbs/fbs-core/internal/http/middleware"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/management"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/setup"
)

func newRouter(cfg config.Config, logger *slog.Logger, app *app) http.Handler {
	managementAuthError := auth.LogInternalErrors(logger, management.WriteAuthError)
	s3AuthError := auth.LogInternalErrors(logger, writeS3AuthError)
	s3Auth := requireS3AuthOrAnonymous(app.authChain, s3AuthError)
	base := httpapi.NewRouter(cfg, logger, func(r chi.Router) {
		s3.RegisterPublicReadRoutes(r, app.objects)
		s3.RegisterShareLinkRoutes(r, app.objects)
		setup.RegisterRoutes(r, app.setup)
		r.Route("/api/management", func(managementRoutes chi.Router) {
			managementRoutes.Use(auth.RequireAuthentication(app.authChain, managementAuthError))
			// Grant routes: authenticated admin or bucket owner (enforced in handlers).
			management.RegisterGrantRoutes(managementRoutes, app.management)
			if app.driveTransfers != nil {
				app.driveTransfers.RegisterRoutes(managementRoutes)
			}
			managementRoutes.Group(func(adminRoutes chi.Router) {
				adminRoutes.Use(auth.RequireRole(iam.RoleAdmin, managementAuthError))
				management.RegisterAdminRoutes(adminRoutes, app.management)
			})
		})
		r.Group(func(s3Routes chi.Router) {
			s3Routes.Use(appmiddleware.S3Headers)
			s3Routes.Use(s3Auth)
			s3.RegisterBucketRoutes(s3Routes, app.objects)
			s3.RegisterObjectReadRoutes(s3Routes, app.objects)
		})
		r.Group(func(s3Routes chi.Router) {
			s3Routes.Use(appmiddleware.S3Headers)
			s3Routes.Use(s3Auth)
			s3.RegisterObjectMutationRoutes(s3Routes, app.objects)
		})
		// registerExtraRoutes is a no-op unless built with -tags testendpoints,
		// which compiles in the /_health/auth debug endpoint.
		registerExtraRoutes(r, app.authChain, auth.LogInternalErrors(logger, writeJSONAuthError))
	})
	withAccessLogs := s3.AccessLogMiddleware(app.objects)(base)
	withBucketCORS := s3.BucketCORSMiddleware(app.objects.Buckets, cfg.CORSAllowedOrigins)(withAccessLogs)
	withVirtualHost := s3.VirtualHostRouter(cfg.S3Domains, cfg.PublicBaseURL)(withBucketCORS)
	return s3.WebsiteRouter(cfg.S3WebsiteDomains, app.objects)(withVirtualHost)
}

// requireS3AuthOrAnonymous authenticates S3 requests when credentials are
// present, rejects invalid credentials immediately, and passes an anonymous
// principal on bucket/object paths so bucket policies and ACLs can authorize
// public access (while keeping ListBuckets on "/" authenticated).
func requireS3AuthOrAnonymous(authenticator auth.Authenticator, onError auth.UnauthorizedResponder) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s3.IsBrowserPostUpload(r) {
				if p, err := authenticator.Authenticate(r); err == nil {
					next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
					return
				}
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Anonymous: true})))
				return
			}
			p, err := authenticator.Authenticate(r)
			if err == nil {
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
				return
			}
			if errors.Is(err, auth.ErrMissingAuth) && r.URL.Path != "/" {
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Anonymous: true})))
				return
			}
			onError(w, r, err)
		})
	}
}

func writeS3AuthError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrMissingAuth):
		w.Header().Set("WWW-Authenticate", `Bearer realm="fbs"`)
		s3.WriteS3Error(w, r, http.StatusUnauthorized, "AccessDenied", "Access denied.")
	case errors.Is(err, auth.ErrInactiveUser), errors.Is(err, auth.ErrForbidden):
		s3.WriteS3Error(w, r, http.StatusForbidden, "AccessDenied", "Access denied.")
	case errors.Is(err, auth.ErrInternal):
		s3.WriteS3Error(w, r, http.StatusInternalServerError, "InternalError", "We encountered an internal error. Please try again.")
	default:
		s3.WriteS3Error(w, r, http.StatusUnauthorized, "AccessDenied", "Access denied.")
	}
}

func writeJSONAuthError(w http.ResponseWriter, _ *http.Request, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	switch {
	case errors.Is(err, auth.ErrMissingAuth):
		w.Header().Set("WWW-Authenticate", `Bearer realm="fbs"`)
		w.WriteHeader(http.StatusUnauthorized)
	case errors.Is(err, auth.ErrUnsupportedScheme):
		w.WriteHeader(http.StatusUnauthorized)
	case errors.Is(err, auth.ErrInactiveUser), errors.Is(err, auth.ErrForbidden):
		w.WriteHeader(http.StatusForbidden)
	case errors.Is(err, auth.ErrInternal):
		w.WriteHeader(http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusUnauthorized)
	}
	json.NewEncoder(w).Encode(map[string]string{"error": "auth failed"})
}
