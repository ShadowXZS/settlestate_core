package http

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"settlestate-core/internal/app"
	"settlestate-core/internal/config"
	"settlestate-core/internal/domain"
)

const (
	maxCorrelationIDLen = 128
	corrIDRandomBytes   = 12
	headerAPIKey        = "X-API-Key"
	headerAuthorization = "Authorization"
	headerTenantID      = "X-Tenant-Id"
	headerActorID       = "X-Actor-Id"
	headerActorRole     = "X-Role"
	bearerPrefix        = "Bearer "
)

type (
	corrIDCtxKey struct{}
	actorCtxKey  struct{}
)

// APIKeyPrincipal is the server-side identity resolved from a hashed API key.
type APIKeyPrincipal struct {
	TenantID, ActorID string
	Role              app.Role
}

// APIKeyStore resolves authenticated principals from peppered HMAC-SHA256 hashes.
type APIKeyStore interface {
	LookupByHash(ctx context.Context, keyHashHex string) (APIKeyPrincipal, bool, error)
}

// OIDCVerifier verifies Bearer JWT tokens and returns server-derived ActorContext.
type OIDCVerifier interface {
	VerifyBearer(ctx context.Context, token string) (app.ActorContext, error)
}

// AuthConfig configures request authentication according to AUTH_MODE.
type AuthConfig struct {
	Mode   config.AuthMode
	Pepper config.Secret
	Keys   APIKeyStore
	OIDC   OIDCVerifier
}

func CorrelationIDFromContext(ctx context.Context) string {
	v, _ := ctx.Value(corrIDCtxKey{}).(string)
	return v
}

func ActorFromContext(ctx context.Context) (app.ActorContext, bool) {
	v, ok := ctx.Value(actorCtxKey{}).(app.ActorContext)
	return v, ok
}

// HashAPIKey derives a deterministic peppered HMAC-SHA256 hex digest of rawKey.
func HashAPIKey(rawKey string, pepper config.Secret) string {
	mac := hmac.New(sha256.New, []byte(pepper.Reveal()))
	mac.Write([]byte(rawKey))
	return hex.EncodeToString(mac.Sum(nil))
}

// ConstantTimeHashEqual compares two hex digests without timing side-channels.
func ConstantTimeHashEqual(a, b string) bool {
	return len(a) > 0 && len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func isValidRole(r app.Role) bool {
	return r == app.RoleViewer || r == app.RoleReconciler || r == app.RoleApprover || r == app.RoleAdmin
}

func isSafeCorrelationID(raw string) bool {
	if len(raw) == 0 || len(raw) > maxCorrelationIDLen {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func generateCorrelationID() string {
	var buf [corrIDRandomBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "req_fallback"
	}
	return "req_" + hex.EncodeToString(buf[:])
}

func correlationIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get(headerCorrelationID))
		if !isSafeCorrelationID(id) {
			id = generateCorrelationID()
		}
		w.Header().Set(headerCorrelationID, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), corrIDCtxKey{}, id)))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status, bytes int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	n, err := s.ResponseWriter.Write(p)
	s.bytes += n
	return n, err
}

func loggingMiddleware(logger *slog.Logger, metrics *Metrics) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			metrics.record(rec.status)
			attrs := []any{"correlation_id", CorrelationIDFromContext(r.Context()), "method", r.Method, "route", r.URL.Path, "status", rec.status, "bytes", rec.bytes, "duration_ms", time.Since(start).Milliseconds()}
			if actor, ok := ActorFromContext(r.Context()); ok {
				attrs = append(attrs, "tenant_id", actor.TenantID, "actor_role", string(actor.Role))
			}
			logger.Info("http_request", attrs...)
		})
	}
}

func authMiddleware(cfg AuthConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, err := authenticateRequest(r, cfg)
			if err != nil {
				WriteError(w, r, err)
				return
			}
			actor.CorrelationID = CorrelationIDFromContext(r.Context())
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, actor)))
		})
	}
}

func authenticateRequest(r *http.Request, cfg AuthConfig) (app.ActorContext, error) {
	switch cfg.Mode {
	case config.AuthModeAPIKey:
		return authenticateAPIKey(r, cfg)
	case config.AuthModeOIDC:
		return authenticateOIDC(r, cfg)
	case config.AuthModeHeader:
		return validActor(strings.TrimSpace(r.Header.Get(headerTenantID)), strings.TrimSpace(r.Header.Get(headerActorID)), app.Role(strings.ToLower(strings.TrimSpace(r.Header.Get(headerActorRole)))))
	case config.AuthModeSandbox:
		return app.ActorContext{TenantID: "tenant-sandbox-demo", ActorID: "actor-sandbox-viewer", Role: app.RoleViewer}, nil
	default:
		return app.ActorContext{}, domain.ErrUnauthorized
	}
}

func validActor(tenantID, actorID string, role app.Role) (app.ActorContext, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(actorID) == "" || !isValidRole(role) {
		return app.ActorContext{}, domain.ErrUnauthorized
	}
	return app.ActorContext{TenantID: tenantID, ActorID: actorID, Role: role}, nil
}

func authenticateAPIKey(r *http.Request, cfg AuthConfig) (app.ActorContext, error) {
	rawKey := strings.TrimSpace(r.Header.Get(headerAPIKey))
	if rawKey == "" || cfg.Keys == nil || cfg.Pepper.Reveal() == "" {
		return app.ActorContext{}, domain.ErrUnauthorized
	}
	p, found, err := cfg.Keys.LookupByHash(r.Context(), HashAPIKey(rawKey, cfg.Pepper))
	if err != nil || !found {
		return app.ActorContext{}, domain.ErrUnauthorized
	}
	return validActor(p.TenantID, p.ActorID, p.Role)
}

func authenticateOIDC(r *http.Request, cfg AuthConfig) (app.ActorContext, error) {
	authz := strings.TrimSpace(r.Header.Get(headerAuthorization))
	if cfg.OIDC == nil || !strings.HasPrefix(authz, bearerPrefix) {
		return app.ActorContext{}, domain.ErrUnauthorized
	}
	token := strings.TrimSpace(strings.TrimPrefix(authz, bearerPrefix))
	if token == "" {
		return app.ActorContext{}, domain.ErrUnauthorized
	}
	actor, err := cfg.OIDC.VerifyBearer(r.Context(), token)
	if err != nil {
		return app.ActorContext{}, domain.ErrUnauthorized
	}
	return validActor(actor.TenantID, actor.ActorID, actor.Role)
}

func requireRoles(allowed ...app.Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, ok := ActorFromContext(r.Context())
			if !ok {
				WriteError(w, r, domain.ErrUnauthorized)
				return
			}
			for _, role := range allowed {
				if actor.Role == role {
					next.ServeHTTP(w, r)
					return
				}
			}
			WriteError(w, r, domain.ErrForbidden)
		})
	}
}

func requireMakerCheckerFlag(flags app.FeatureFlags) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if flags != nil && !flags.MakerCheckerEnabled() {
				WriteError(w, r, NewMakerCheckerDisabledError())
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
