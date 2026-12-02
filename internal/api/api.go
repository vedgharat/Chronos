// Package api exposes the versioned Chronos application over same-origin HTTP.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chronos/internal/auth"
	"chronos/internal/jobs"
	"chronos/internal/persistence"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const sessionCookie = "chronos_session"

type Options struct {
	Demo            bool
	Origin          string
	EnrollmentToken string
	WebDirectory    string
	DemoFiles       map[[32]byte]bool
	OpenAPI         []byte
}

type Server struct {
	authAttempts authBudget
	heavySlots   chan struct{}
	db           *persistence.Store
	jobs         *jobs.Queue
	auth         *auth.Service
	options      Options
	metrics      *prometheus.Registry
	duration     *prometheus.HistogramVec
}

func New(db *persistence.Store, jobs *jobs.Queue, options Options) (*Server, http.Handler, error) {
	origin, err := url.Parse(options.Origin)
	if err != nil || origin.Host == "" || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" || origin.User != nil {
		return nil, nil, errors.New("invalid Chronos HTTP origin")
	}
	server := &Server{db: db, jobs: jobs, auth: auth.New(db), options: options, metrics: prometheus.NewRegistry(), heavySlots: make(chan struct{}, 4)}
	server.duration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "chronos_http_request_seconds", Help: "HTTP request duration by route and status class.", Buckets: prometheus.DefBuckets,
	}, []string{"route", "status"})
	server.metrics.MustRegister(server.duration, collectors.NewGoCollector(), jobs.Metrics())
	router := chi.NewRouter()
	router.Use(server.headers)
	router.Use(server.checkHost(origin.Host))
	router.Use(middleware.Recoverer)
	router.Use(middleware.Compress(4, "text/html", "text/css", "application/javascript"))
	router.Use(server.measure)
	router.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, 200, map[string]string{"status": "ok"}) })
	router.Get("/readyz", server.ready)
	router.Get("/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(options.OpenAPI)
	})
	router.Get("/metrics", promhttp.HandlerFor(server.metrics, promhttp.HandlerOpts{}).ServeHTTP)

	guard := http.NewCrossOriginProtection()
	guard.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		problem(w, r, 403, "cross-origin request rejected")
	}))
	router.Route("/api/v1", func(r chi.Router) {
		r.Use(guard.Handler)
		r.Use(server.requestTimeout)
		r.Get("/bootstrap", server.bootstrap)
		r.With(server.limitedAuth).Post("/session", server.login)
		r.With(server.limitedAuth).Post("/session/enroll", server.enroll)
		r.With(server.limitedAuth).Post("/session/demo", server.demoSession)
		r.Group(func(r chi.Router) {
			r.Use(server.authenticate)
			r.Get("/session", server.session)
			r.Delete("/session", server.logout)
			r.Get("/workspaces", server.workspaces)
			r.Group(func(r chi.Router) {
				r.Use(server.workspace)
				r.Get("/accounts", server.accounts)
				r.With(server.expensive).Get("/overview", server.overview)
				r.Get("/revisions", server.revisions)
				r.With(server.expensive).Get("/state", server.state)
				r.With(server.expensive).Get("/resources", server.state)
				r.Get("/resources/{id}", server.resource)
				r.Get("/resources/{id}/history", server.history)
				r.Get("/resources/{id}/correlations", server.correlations)
				r.With(server.expensive).Get("/topology", server.topology)
				r.With(server.expensive).Get("/timeline", server.timeline)
				r.With(server.expensive).Get("/events", server.timeline)
				r.Get("/events/{id}", server.event)
				r.With(server.expensive).Post("/comparisons", server.comparison)
				r.With(server.expensive).Get("/findings", server.findings)
				r.Get("/findings/{id}", server.finding)
				r.Get("/coverage", server.coverage)
				r.Get("/imports", server.artifacts)
				r.Get("/imports/{id}", server.artifact)
				r.With(requireWrite).Post("/imports", server.upload)
				r.With(requireWrite).Delete("/imports/{id}", server.cancelImport)
				r.Get("/evidence", server.artifacts)
				r.Get("/evidence/{id}", server.artifact)
				r.Get("/evidence/{id}/records", server.occurrences)
				r.With(requireWrite, server.expensive).Get("/evidence/{id}/original", server.original)
				r.With(requireWrite).Post("/evidence/{id}/verify", server.verifyEvidence)
				r.Get("/investigations", server.cases)
				r.Get("/investigations/{id}", server.caseDetails)
				r.With(requireWrite).Post("/investigations", server.createCase)
				r.With(requireWrite).Patch("/investigations/{id}", server.updateCase)
				r.Get("/investigations/{id}/exports", server.caseExports)
				r.With(requireWrite, server.expensive).Post("/investigations/{id}/exports", server.createExport)
				r.Get("/exports/{id}", server.export)
				r.With(requireWrite, server.expensive).Get("/exports/{id}/bundle", server.bundle)
				r.With(requireAdmin).Get("/audit", server.auditLog)
				r.With(requireAdmin).Post("/members", server.addMember)
			})
		})
		r.NotFound(func(w http.ResponseWriter, r *http.Request) { problem(w, r, 404, "unknown API endpoint") })
		r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) { problem(w, r, 405, "method not allowed") })
	})
	router.Get("/*", server.web)
	return server, router, nil
}

type contextKey int

const (
	requestKey contextKey = iota
	sessionKey
	workspaceKey
)

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := jobs.ID()
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if s.secure() {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestKey, id)))
	})
}

func (s *Server) measure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		route := chi.RouteContext(r.Context()).RoutePattern()
		if route == "" {
			route = "unknown"
		}
		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		s.duration.WithLabelValues(route, fmt.Sprintf("%dxx", status/100)).Observe(time.Since(start).Seconds())
		if strings.HasPrefix(route, "/api/") {
			slog.InfoContext(r.Context(), "request", "request_id", r.Context().Value(requestKey), "method", r.Method, "route", route, "status", status, "duration_ms", time.Since(start).Milliseconds())
		}
	})
}

func (s *Server) requestTimeout(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		duration := 20 * time.Second
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/imports" {
			duration = 90 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), duration)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.Pool.Ping(ctx); err != nil {
		problem(w, r, 503, "database unavailable")
		return
	}
	jsonResponse(w, 200, map[string]string{"status": "ready"})
}

func (s *Server) web(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimPrefix(r.URL.Path, "/")
	if target != "chronos.svg" && !strings.HasPrefix(target, "assets/") {
		target = "index.html"
	}
	if s.options.WebDirectory == "" {
		problem(w, r, 404, "web assets are unavailable")
		return
	}
	root, err := os.OpenRoot(s.options.WebDirectory)
	if err != nil {
		problem(w, r, 404, "web assets are unavailable")
		return
	}
	defer root.Close()
	file, err := root.Open(filepath.FromSlash(target))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if target == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
	}
	http.ServeContent(w, r, filepath.Base(target), info.ModTime(), file)
}

type details struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Detail    string `json:"detail"`
	RequestID any    `json:"requestId"`
}

func problem(w http.ResponseWriter, r *http.Request, status int, message string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(details{"about:blank", http.StatusText(status), status, message, r.Context().Value(requestKey)})
}
func jsonResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, persistence.ErrNotFound):
		problem(w, r, 404, err.Error())
	case errors.Is(err, persistence.ErrRevision), errors.Is(err, persistence.ErrLimit), errors.Is(err, auth.ErrValidation):
		problem(w, r, 400, err.Error())
	case errors.Is(err, persistence.ErrConflict), errors.Is(err, auth.ErrEnrollment):
		problem(w, r, 409, err.Error())
	case errors.Is(err, auth.ErrCredentials):
		problem(w, r, 401, err.Error())
	case errors.Is(err, auth.ErrBusy), errors.Is(err, jobs.ErrCapacity):
		problem(w, r, 429, err.Error())
	case errors.Is(err, jobs.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		problem(w, r, 503, err.Error())
	default:
		slog.ErrorContext(r.Context(), "request failed", "request_id", r.Context().Value(requestKey), "error_kind", fmt.Sprintf("%T", err))
		problem(w, r, 500, "local processing failed")
	}
}
func decode(w http.ResponseWriter, r *http.Request, value any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		problem(w, r, 415, "expected application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil || d.Decode(new(any)) != io.EOF {
		problem(w, r, 400, "invalid JSON request")
		return false
	}
	return true
}

type sessionValue struct {
	identity auth.Identity
	token    string
	bearer   bool
}

func sessionFrom(r *http.Request) sessionValue { return r.Context().Value(sessionKey).(sessionValue) }
func workspaceFrom(r *http.Request) auth.Workspace {
	return r.Context().Value(workspaceKey).(auth.Workspace)
}
func actor(r *http.Request) string { return sessionFrom(r).identity.Name }
func (s *Server) secure() bool     { return strings.HasPrefix(s.options.Origin, "https://") }

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var token string
		bearer := strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
		if bearer {
			token = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		} else if c, err := r.Cookie(sessionCookie); err == nil {
			token = c.Value
		}
		identity, err := s.auth.Identity(r.Context(), token, s.options.Demo)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !bearer && (r.Header.Get("Origin") != s.options.Origin ||
				subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Chronos-CSRF")), []byte(identity.CSRF)) != 1) {
				problem(w, r, 403, "request origin or CSRF token rejected")
				return
			}
		}
		value := sessionValue{identity, token, bearer}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey, value)))
	})
}
func (s *Server) workspace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity := sessionFrom(r).identity
		id := r.Header.Get("X-Chronos-Workspace")
		if id == "" && len(identity.Workspaces) == 1 {
			id = identity.Workspaces[0].ID
		}
		ws, ok := identity.Workspace(id)
		if !ok {
			problem(w, r, 404, "workspace unavailable")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), workspaceKey, ws)))
	})
}
func requireWrite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if workspaceFrom(r).Role == auth.Analyst {
			problem(w, r, 403, "investigator access required")
			return
		}
		next.ServeHTTP(w, r)
	})
}
func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if workspaceFrom(r).Role != auth.Administrator {
			problem(w, r, 403, "administrator access required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) checkHost(expected string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.EqualFold(r.Host, expected) {
				problem(w, r, http.StatusBadRequest, "unexpected HTTP host")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
