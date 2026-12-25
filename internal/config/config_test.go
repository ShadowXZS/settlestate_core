package config_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"settlestate-core/internal/config"
)

const (
	testDSN    = "postgres://settle:super-secret-db-pass@localhost:5432/settlestate?sslmode=disable"
	testPepper = "pepper-value-with-enough-length-0123"
)

func mapLookup(env map[string]string) config.LookupEnvFunc {
	return func(key string) (string, bool) { v, ok := env[key]; return v, ok }
}

func baseEnv() map[string]string {
	return map[string]string{"DATABASE_URL": testDSN, "API_KEY_PEPPER": testPepper}
}

func TestLoad_Defaults(t *testing.T) {
	t.Parallel()
	cfg, err := config.Load(mapLookup(baseEnv()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Port != config.DefaultPort || cfg.Addr() != ":8080" || cfg.OTLPEndpoint != "" {
		t.Fatalf("unexpected defaults: port=%d addr=%q otlp=%q", cfg.Port, cfg.Addr(), cfg.OTLPEndpoint)
	}
	if cfg.AuthMode != config.AuthModeAPIKey || cfg.LogLevel != config.LogLevelInfo {
		t.Fatalf("got auth=%q log=%q, want api_key/info", cfg.AuthMode, cfg.LogLevel)
	}
	if !cfg.Flags.MakerChecker || cfg.Flags.ShadowReplay {
		t.Fatalf("got flags=%+v, want MakerChecker=true ShadowReplay=false", cfg.Flags)
	}
	if cfg.DatabaseURL.Reveal() != testDSN || cfg.APIKeyPepper.Reveal() != testPepper {
		t.Fatal("secret Reveal() did not preserve configured value")
	}
}

func TestLoad_ExplicitOverrides(t *testing.T) {
	t.Parallel()
	env := map[string]string{
		"DATABASE_URL": "postgresql://app@db:5432/prod", "PORT": "9090", "AUTH_MODE": "Header",
		"LOG_LEVEL": "DEBUG", "OTEL_EXPORTER_OTLP_ENDPOINT": "https://otel.internal:4318",
		"FEATURE_FLAG_MAKER_CHECKER": "false", "FEATURE_FLAG_SHADOW_REPLAY": "true",
	}
	cfg, err := config.Load(mapLookup(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Port != 9090 || cfg.Addr() != ":9090" || cfg.OTLPEndpoint != "https://otel.internal:4318" {
		t.Fatalf("unexpected overrides: %+v", cfg)
	}
	if cfg.AuthMode != config.AuthModeHeader || cfg.LogLevel != config.LogLevelDebug || cfg.Flags.MakerChecker || !cfg.Flags.ShadowReplay {
		t.Fatalf("unexpected overrides: auth=%q log=%q flags=%+v", cfg.AuthMode, cfg.LogLevel, cfg.Flags)
	}
}

func TestLoad_DatabaseURLValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, val, secret string
		set               bool
		wantErr           error
	}{
		{"missing", "", "", false, config.ErrMissingEnv},
		{"empty", "   ", "", true, config.ErrMissingEnv},
		{"bad_scheme", "mysql://u:leakpass1@db:3306/app", "leakpass1", true, config.ErrInvalidEnv},
		{"no_host", "postgres:///app", "", true, config.ErrInvalidEnv},
		{"malformed", "postgres://u:leakpass2@[::1", "leakpass2", true, config.ErrInvalidEnv},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"API_KEY_PEPPER": testPepper}
			if tc.set {
				env["DATABASE_URL"] = tc.val
			}
			_, err := config.Load(mapLookup(env))
			if !errors.Is(err, tc.wantErr) || (tc.secret != "" && strings.Contains(err.Error(), tc.secret)) {
				t.Fatalf("got err=%v, want %v without secret", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_PortValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		val     string
		want    int
		wantErr bool
	}{
		{"", 8080, false}, {"1", 1, false}, {"65535", 65535, false},
		{"0", 0, true}, {"-1", 0, true}, {"65536", 0, true}, {"abc", 0, true}, {"80.5", 0, true}, {"+8080", 0, true},
	}
	for _, tc := range cases {
		t.Run("port_"+tc.val, func(t *testing.T) {
			t.Parallel()
			env := baseEnv()
			env["PORT"] = tc.val
			cfg, err := config.Load(mapLookup(env))
			if tc.wantErr && !errors.Is(err, config.ErrInvalidEnv) {
				t.Fatalf("got err=%v, want ErrInvalidEnv", err)
			}
			if !tc.wantErr && (err != nil || cfg.Port != tc.want) {
				t.Fatalf("got port=%d err=%v, want %d nil", cfg.Port, err, tc.want)
			}
		})
	}
}

func TestLoad_AuthModeAndPepperValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, mode, pepper string
		setPep             bool
		wantErr            error
	}{
		{"missing_pepper", "api_key", "", false, config.ErrMissingEnv},
		{"short_pepper", "api_key", "shortsecret", true, config.ErrInvalidEnv},
		{"padded_pepper", "api_key", " " + testPepper, true, config.ErrInvalidEnv},
		{"invalid_mode", "disabled", testPepper, true, config.ErrInvalidEnv},
		{"oidc_no_pepper", "oidc", "", false, nil},
		{"header_ws_pepper", "header", "   ", true, config.ErrInvalidEnv},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"DATABASE_URL": testDSN, "AUTH_MODE": tc.mode}
			if tc.setPep {
				env["API_KEY_PEPPER"] = tc.pepper
			}
			_, err := config.Load(mapLookup(env))
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected err: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) || (strings.TrimSpace(tc.pepper) != "" && strings.Contains(err.Error(), strings.TrimSpace(tc.pepper))) {
				t.Fatalf("got err=%v, want %v without pepper", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_LogLevelOTLPAndJoinedErrors(t *testing.T) {
	t.Parallel()
	env := baseEnv()
	env["LOG_LEVEL"] = "trace"
	env["OTEL_EXPORTER_OTLP_ENDPOINT"] = "http://user:otlpsecret@otel:4318"
	_, err := config.Load(mapLookup(env))
	if !errors.Is(err, config.ErrInvalidEnv) || !strings.Contains(err.Error(), "LOG_LEVEL") || !strings.Contains(err.Error(), "OTEL_EXPORTER_OTLP_ENDPOINT") {
		t.Fatalf("expected joined invalid errors, got: %v", err)
	}
	if strings.Contains(err.Error(), "otlpsecret") {
		t.Fatalf("error leaked OTLP credential: %v", err)
	}
}

func TestLoad_FeatureFlagsParsing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		key, val string
		want     bool
		wantErr  bool
	}{
		{"FEATURE_FLAG_MAKER_CHECKER", "", true, false}, {"FEATURE_FLAG_MAKER_CHECKER", "FALSE", false, false},
		{"FEATURE_FLAG_MAKER_CHECKER", "0", false, false}, {"FEATURE_FLAG_MAKER_CHECKER", "off", false, false},
		{"FEATURE_FLAG_MAKER_CHECKER", "no", false, false}, {"FEATURE_FLAG_MAKER_CHECKER", "1", true, false},
		{"FEATURE_FLAG_MAKER_CHECKER", "maybe", false, true}, {"FEATURE_FLAG_SHADOW_REPLAY", "", false, false},
		{"FEATURE_FLAG_SHADOW_REPLAY", "TRUE", true, false}, {"FEATURE_FLAG_SHADOW_REPLAY", "on", true, false},
		{"FEATURE_FLAG_SHADOW_REPLAY", "yes", true, false}, {"FEATURE_FLAG_SHADOW_REPLAY", "2", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.key+"_"+tc.val, func(t *testing.T) {
			t.Parallel()
			env := baseEnv()
			env[tc.key] = tc.val
			cfg, err := config.Load(mapLookup(env))
			got := cfg.Flags.MakerChecker
			if tc.key == "FEATURE_FLAG_SHADOW_REPLAY" {
				got = cfg.Flags.ShadowReplay
			}
			if tc.wantErr && !errors.Is(err, config.ErrInvalidEnv) {
				t.Fatalf("got err=%v, want ErrInvalidEnv", err)
			}
			if !tc.wantErr && (err != nil || got != tc.want) {
				t.Fatalf("%s=%q got %t err=%v, want %t nil", tc.key, tc.val, got, err, tc.want)
			}
		})
	}
}

func TestConfig_RedactsSecretsAndFlagCatalog(t *testing.T) {
	t.Parallel()
	env := baseEnv()
	env["DATABASE_URL"] = testDSN + "&password=query-secret-val"
	cfg, err := config.Load(mapLookup(env))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("loaded", "cfg", cfg)
	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json marshal failed: %v", err)
	}
	rawText, err := cfg.APIKeyPepper.MarshalText()
	if err != nil {
		t.Fatalf("text marshal failed: %v", err)
	}
	for _, out := range []string{cfg.String(), fmt.Sprintf("%#v", cfg), cfg.RedactedDatabaseURL(), cfg.APIKeyPepper.String(), string(rawJSON), string(rawText), buf.String()} {
		if strings.Contains(out, "super-secret-db-pass") || strings.Contains(out, "query-secret-val") || strings.Contains(out, testPepper) {
			t.Fatalf("secret leaked in output: %s", out)
		}
	}
	if !strings.Contains(cfg.RedactedDatabaseURL(), "settle:REDACTED@localhost:5432") || !strings.Contains(cfg.RedactedDatabaseURL(), "password=REDACTED") {
		t.Fatalf("unexpected redacted DSN: %s", cfg.RedactedDatabaseURL())
	}
	if _, err := config.Load(nil); !errors.Is(err, config.ErrInvalidEnv) {
		t.Fatalf("nil lookup got err=%v, want ErrInvalidEnv", err)
	}
	catalog := config.FlagCatalog()
	if len(catalog) != 2 || catalog[0].Owner == "" || catalog[1].Owner == "" {
		t.Fatalf("unexpected flag catalog: %+v", catalog)
	}
	catalog[0].Owner = "mutated"
	if config.FlagCatalog()[0].Owner == "mutated" {
		t.Fatal("FlagCatalog returned shared mutable slice")
	}
}
