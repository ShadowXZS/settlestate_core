// Package config loads, validates, and redacts runtime configuration and feature flags.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	DefaultPort, minPort, maxPort, minPepperLength = 8080, 1, 65535, 16
	redactedValue                                  = "[REDACTED]"
	defaultMakerCheckerOn, defaultShadowReplayOff  = true, false
	envDatabaseURL, envPort, envAuthMode           = "DATABASE_URL", "PORT", "AUTH_MODE"
	envAPIKeyPepper, envLogLevel, envOTLPEndpoint  = "API_KEY_PEPPER", "LOG_LEVEL", "OTEL_EXPORTER_OTLP_ENDPOINT"
	envFlagMakerChecker, envFlagShadowReplay       = "FEATURE_FLAG_MAKER_CHECKER", "FEATURE_FLAG_SHADOW_REPLAY"
)

var (
	ErrMissingEnv = errors.New("missing required environment variable")
	ErrInvalidEnv = errors.New("invalid environment variable")
)

type Secret string

func (s Secret) Reveal() string               { return string(s) }
func (s Secret) String() string               { return redactedValue }
func (s Secret) GoString() string             { return redactedValue }
func (s Secret) LogValue() slog.Value         { return slog.StringValue(redactedValue) }
func (s Secret) MarshalText() ([]byte, error) { return []byte(redactedValue), nil }
func (s Secret) MarshalJSON() ([]byte, error) { return json.Marshal(redactedValue) }

type AuthMode string
type LogLevel string

const (
	AuthModeAPIKey  AuthMode = "api_key"
	AuthModeHeader  AuthMode = "header"
	AuthModeOIDC    AuthMode = "oidc"
	AuthModeSandbox AuthMode = "sandbox"
	LogLevelDebug  LogLevel = "debug"
	LogLevelInfo   LogLevel = "info"
	LogLevelWarn   LogLevel = "warn"
	LogLevelError  LogLevel = "error"
)

type FeatureFlags struct {
	MakerChecker bool
	ShadowReplay bool
}

type FlagSpec struct {
	Key, Owner, Purpose, Lifecycle string
	Default, KillSwitchValue       bool
}

func FlagCatalog() []FlagSpec {
	return []FlagSpec{
		{envFlagMakerChecker, "finops-security", "Enforces Maker-Checker SoD above approval threshold", "active", defaultMakerCheckerOn, false},
		{envFlagShadowReplay, "ledger-core", "Enables shadow-replay rule simulation endpoints and studio", "active", defaultShadowReplayOff, false},
	}
}

type Config struct {
	DatabaseURL  Secret
	Port         int
	AuthMode     AuthMode
	APIKeyPepper Secret
	LogLevel     LogLevel
	OTLPEndpoint string
	Flags        FeatureFlags
}

func (c Config) Addr() string                { return fmt.Sprintf(":%d", c.Port) }
func (c Config) RedactedDatabaseURL() string { return redactURL(c.DatabaseURL.Reveal()) }
func (c Config) GoString() string            { return c.String() }
func (c Config) String() string {
	return fmt.Sprintf("Config{DatabaseURL:%s Port:%d AuthMode:%s APIKeyPepper:%s LogLevel:%s OTLPEndpoint:%q Flags:{MakerChecker:%t ShadowReplay:%t}}",
		c.RedactedDatabaseURL(), c.Port, c.AuthMode, c.APIKeyPepper, c.LogLevel, c.OTLPEndpoint, c.Flags.MakerChecker, c.Flags.ShadowReplay)
}
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("database_url", c.RedactedDatabaseURL()), slog.Int("port", c.Port),
		slog.String("auth_mode", string(c.AuthMode)), slog.String("api_key_pepper", c.APIKeyPepper.String()),
		slog.String("log_level", string(c.LogLevel)), slog.String("otel_exporter_otlp_endpoint", c.OTLPEndpoint),
		slog.Bool("feature_flag_maker_checker", c.Flags.MakerChecker), slog.Bool("feature_flag_shadow_replay", c.Flags.ShadowReplay),
	)
}

type LookupEnvFunc func(key string) (string, bool)

func LoadFromEnv() (Config, error) { return Load(os.LookupEnv) }

func Load(lookup LookupEnvFunc) (Config, error) {
	if lookup == nil {
		return Config{}, fmt.Errorf("%w: lookup function is nil", ErrInvalidEnv)
	}
	var errs []error
	dbURL, e1 := parseDatabaseURL(lookup)
	port, e2 := parsePort(lookup)
	authMode, e3 := parseAuthMode(lookup)
	var pepper Secret
	var e4 error
	if e3 == nil {
		pepper, e4 = parsePepper(lookup, authMode)
	}
	logLevel, e5 := parseLogLevel(lookup)
	otelEndpoint, e6 := parseOTLPEndpoint(lookup)
	makerChecker, e7 := parseBoolFlag(lookup, envFlagMakerChecker, defaultMakerCheckerOn)
	shadowReplay, e8 := parseBoolFlag(lookup, envFlagShadowReplay, defaultShadowReplayOff)
	for _, err := range []error{e1, e2, e3, e4, e5, e6, e7, e8} {
		if err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return Config{dbURL, port, authMode, pepper, logLevel, otelEndpoint, FeatureFlags{makerChecker, shadowReplay}}, nil
}

func parseDatabaseURL(lookup LookupEnvFunc) (Secret, error) {
	raw, ok := lookup(envDatabaseURL)
	val := strings.TrimSpace(raw)
	if !ok || val == "" {
		return "", fmt.Errorf("%w: %s", ErrMissingEnv, envDatabaseURL)
	}
	u, err := url.Parse(val)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		return "", fmt.Errorf("%w: %s must be a valid postgres:// or postgresql:// URL with host", ErrInvalidEnv, envDatabaseURL)
	}
	return Secret(val), nil
}

func parsePort(lookup LookupEnvFunc) (int, error) {
	raw, ok := lookup(envPort)
	val := strings.TrimSpace(raw)
	if !ok || val == "" {
		return DefaultPort, nil
	}
	p, err := strconv.Atoi(val)
	if strings.HasPrefix(val, "+") || err != nil || p < minPort || p > maxPort {
		return 0, fmt.Errorf("%w: %s must be an integer between %d and %d", ErrInvalidEnv, envPort, minPort, maxPort)
	}
	return p, nil
}
func parseAuthMode(lookup LookupEnvFunc) (AuthMode, error) {
	raw, ok := lookup(envAuthMode)
	val := strings.ToLower(strings.TrimSpace(raw))
	if !ok || val == "" {
		return AuthModeAPIKey, nil
	}
	switch AuthMode(val) {
	case AuthModeAPIKey, AuthModeHeader, AuthModeOIDC, AuthModeSandbox:
		return AuthMode(val), nil
	}
	return "", fmt.Errorf("%w: %s must be one of api_key, header, oidc, sandbox", ErrInvalidEnv, envAuthMode)
}
func parsePepper(lookup LookupEnvFunc, mode AuthMode) (Secret, error) {
	raw, ok := lookup(envAPIKeyPepper)
	trimmed := strings.TrimSpace(raw)
	if mode != AuthModeAPIKey {
		if ok && raw != "" && trimmed == "" {
			return "", fmt.Errorf("%w: %s must not be whitespace-only", ErrInvalidEnv, envAPIKeyPepper)
		}
		return Secret(raw), nil
	}
	if !ok || trimmed == "" {
		return "", fmt.Errorf("%w: %s is required when %s=api_key", ErrMissingEnv, envAPIKeyPepper, envAuthMode)
	}
	if len(raw) != len(trimmed) || len(raw) < minPepperLength {
		return "", fmt.Errorf("%w: %s must be at least %d characters without outer whitespace", ErrInvalidEnv, envAPIKeyPepper, minPepperLength)
	}
	return Secret(raw), nil
}
func parseLogLevel(lookup LookupEnvFunc) (LogLevel, error) {
	raw, ok := lookup(envLogLevel)
	val := strings.ToLower(strings.TrimSpace(raw))
	if !ok || val == "" {
		return LogLevelInfo, nil
	}
	switch LogLevel(val) {
	case LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError:
		return LogLevel(val), nil
	}
	return "", fmt.Errorf("%w: %s must be one of debug, info, warn, error", ErrInvalidEnv, envLogLevel)
}
func parseOTLPEndpoint(lookup LookupEnvFunc) (string, error) {
	raw, ok := lookup(envOTLPEndpoint)
	val := strings.TrimSpace(raw)
	if !ok || val == "" {
		return "", nil
	}
	u, err := url.Parse(val)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("%w: %s must be an http:// or https:// URL with host and no credentials", ErrInvalidEnv, envOTLPEndpoint)
	}
	return val, nil
}
func parseBoolFlag(lookup LookupEnvFunc, key string, defaultVal bool) (bool, error) {
	raw, ok := lookup(key)
	val := strings.ToLower(strings.TrimSpace(raw))
	if !ok || val == "" {
		return defaultVal, nil
	}
	switch val {
	case "true", "1", "on", "yes":
		return true, nil
	case "false", "0", "off", "no":
		return false, nil
	}
	return defaultVal, fmt.Errorf("%w: %s must be a boolean (true/false, 1/0, on/off, yes/no)", ErrInvalidEnv, key)
}
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return redactedValue
	}
	if u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			u.User = url.UserPassword(u.User.Username(), "REDACTED")
		}
	}
	q := u.Query()
	for _, key := range []string{"password", "sslpassword"} {
		if q.Has(key) {
			q.Set(key, "REDACTED")
			u.RawQuery = q.Encode()
		}
	}
	return u.String()
}
