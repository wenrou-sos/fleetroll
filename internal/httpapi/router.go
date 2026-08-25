package httpapi

import (
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"fleetroll/frontend"
	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/service"
	"fleetroll/internal/store"
)

type Services struct {
	Devices        *service.DeviceService
	Configurations *service.ConfigurationService
	Rollouts       *service.RolloutService
	Queries        *service.QueryService
}

type Options struct {
	Logger         *slog.Logger
	Repository     store.Repository
	Clock          clock.Clock
	RequestTimeout time.Duration
	MaxBodyBytes   int64
}

func NewRouter(services Services, options Options) http.Handler {
	if services.Devices == nil || services.Configurations == nil || services.Rollouts == nil || services.Queries == nil {
		panic("http api requires all services")
	}
	if options.Logger == nil || options.Repository == nil || options.Clock == nil {
		panic("http api requires logger, repository, and clock")
	}
	devices := deviceHandler{service: services.Devices, maxBodyBytes: options.MaxBodyBytes}
	configs := configurationHandler{service: services.Configurations, maxBodyBytes: options.MaxBodyBytes}
	rollouts := rolloutHandler{service: services.Rollouts, maxBodyBytes: options.MaxBodyBytes}
	queries := queryHandler{service: services.Queries}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeData(w, http.StatusOK, map[string]string{"status": "healthy"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := options.Repository.Ping(r.Context()); err != nil {
			writeError(w, r, domain.Internal("database is not ready", err))
			return
		}
		writeData(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	mux.HandleFunc("GET /api/devices", devices.collection)
	mux.HandleFunc("POST /api/devices", devices.collection)
	mux.HandleFunc("GET /api/devices/{id}", devices.get)
	mux.HandleFunc("POST /api/devices/{id}/reports", devices.report)

	mux.HandleFunc("GET /api/configs", configs.collection)
	mux.HandleFunc("POST /api/configs", configs.collection)
	mux.HandleFunc("GET /api/configs/{id}", configs.get)
	mux.HandleFunc("PUT /api/configs/{id}", configs.update)
	mux.HandleFunc("POST /api/configs/{id}/publish", configs.publish)

	mux.HandleFunc("GET /api/rollouts", rollouts.collection)
	mux.HandleFunc("POST /api/rollouts", rollouts.collection)
	mux.HandleFunc("GET /api/rollouts/{id}", rollouts.get)
	for _, action := range []string{"start", "pause", "resume", "rollback", "cancel"} {
		mux.HandleFunc("POST /api/rollouts/{id}/"+action, rollouts.transition(action))
	}
	mux.HandleFunc("GET /api/drift", queries.drift)
	mux.HandleFunc("GET /api/audit", queries.audit)

	assets, err := fs.Sub(frontend.Files, ".")
	if err != nil {
		panic("prepare embedded frontend: " + err.Error())
	}
	fileServer := http.FileServer(http.FS(assets))
	mux.Handle("GET /", spaHandler{files: assets, server: fileServer})

	chain := middleware{
		logger: options.Logger, repo: options.Repository, clock: options.Clock,
		requestTimeout: options.RequestTimeout, maxBodyBytes: options.MaxBodyBytes,
	}
	return chain.wrap(securityHeaders(mux))
}

type spaHandler struct {
	files  fs.FS
	server http.Handler
}

func (h spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == "/" {
		path = "index.html"
	} else {
		path = path[1:]
	}
	if _, err := fs.Stat(h.files, path); err == nil {
		h.server.ServeHTTP(w, r)
		return
	}
	index, err := fs.ReadFile(h.files, "index.html")
	if err != nil {
		http.Error(w, "frontend unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(index)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}
