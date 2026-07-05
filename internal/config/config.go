package config

import (
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/locale"
	"github.com/joho/godotenv"
)

type Config struct {
	Service      ServiceConfig
	Database     DatabaseConfig
	NATS         NATSConfig
	Localization LocalizationConfig
	Google       GoogleConfig
	S3           S3Config
	VideoService VideoServiceConfig
}

type ServiceConfig struct {
	Name              string
	Host              string
	Port              int
	EnableReflection  bool
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	ShutdownTimeout   time.Duration
	PublicEndpoints   map[string]bool
	InternalEndpoints map[string]bool
}

type DatabaseConfig struct {
	URL             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

type NATSConfig struct {
	Servers                []string
	AuthToken              string
	Durable                string
	TextUpsertSubject      string
	TextDeleteSubject      string
	SubtitleRequestSubject string
	UserEventSubject       string
	PullBatchSize          int
	TextUpsertConcurrency  int
	TextDeleteConcurrency  int
	SubtitleConcurrency    int
	FetchTimeout           time.Duration
	AckWait                time.Duration
	AckProgressInterval    time.Duration
}

type LocalizationConfig struct {
	SupportedLocales     []string
	DefaultLocale        string
	NormalizationVersion int
	GlossaryVersion      string
	MaxTextLength        int
	SubtitleJobTimeout   time.Duration
	SpeechMinConfidence  float64
}

type GoogleConfig struct {
	ProjectID           string
	TranslateLocation   string
	TranslateModel      string
	SpeechLocation      string
	SpeechEndpoint      string
	SpeechModel         string
	SpeechStagingBucket string
	GlossaryBucket      string
}

type S3Config struct {
	Endpoint         string
	Region           string
	AccessKeyID      string
	SecretAccessKey  string
	MediaBucket      string
	VideoInputBucket string
	UsePathStyle     bool
	MediaCDNDomain   string
}

type VideoServiceConfig struct {
	URL     string
	Timeout time.Duration
}

func Load() (*Config, error) {
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, relying on environment variables")
	}

	cfg := &Config{
		Service: ServiceConfig{
			Name:             getenv("SERVICE_NAME", "vihi-localization-service"),
			Host:             getenv("SERVICE_HOST", "0.0.0.0"),
			Port:             getenvInt("SERVICE_PORT", 8021),
			EnableReflection: getenvBool("SERVICE_ENABLE_REFLECTION", true),
			ReadTimeout:      getenvDuration("SERVICE_READ_TIMEOUT", 30*time.Second),
			WriteTimeout:     getenvDuration("SERVICE_WRITE_TIMEOUT", 30*time.Second),
			ShutdownTimeout:  getenvDuration("SERVICE_SHUTDOWN_TIMEOUT", 15*time.Second),
			PublicEndpoints:  map[string]bool{},
			InternalEndpoints: map[string]bool{
				"/localization.v1.LocalizationService/ResolveText":        true,
				"/localization.v1.LocalizationService/BatchResolveText":   true,
				"/localization.v1.LocalizationService/UpsertTextResource": true,
				"/localization.v1.LocalizationService/DeleteTextResource": true,
				"/localization.v1.LocalizationService/RequestSubtitleJob": true,
				"/localization.v1.LocalizationService/GetSubtitleJob":     true,
			},
		},
		Database: DatabaseConfig{
			URL: databaseURL(),
			// Default sized for the merged server+worker binary: the API
			// request path and all consumer lanes share this one pool.
			MaxOpenConns:    getenvInt("DB_MAX_OPEN_CONNS", 50),
			MaxIdleConns:    getenvInt("DB_MAX_IDLE_CONNS", 5),
			ConnMaxLifetime: getenvDuration("DB_CONN_MAX_LIFETIME", 5*time.Minute),
		},
		NATS: NATSConfig{
			Servers:                getenvSlice("NATS_SERVERS", []string{}),
			AuthToken:              getenv("NATS_AUTH_TOKEN", ""),
			Durable:                getenv("NATS_DURABLE", "localization-worker"),
			TextUpsertSubject:      getenv("NATS_TEXT_UPSERT_SUBJECT", "vihi.localization.text.upserted.v1"),
			TextDeleteSubject:      getenv("NATS_TEXT_DELETE_SUBJECT", "vihi.localization.text.deleted.v1"),
			SubtitleRequestSubject: getenv("NATS_SUBTITLE_REQUEST_SUBJECT", "vihi.localization.subtitles.requested.v1"),
			UserEventSubject:       getenv("NATS_SUBJECT_USER_EVENTS", "vihi.user.events.v1"),
			PullBatchSize:          getenvInt("NATS_PULL_BATCH_SIZE", 1),
			TextUpsertConcurrency:  getenvInt("NATS_TEXT_UPSERT_CONCURRENCY", 1),
			TextDeleteConcurrency:  getenvInt("NATS_TEXT_DELETE_CONCURRENCY", 1),
			SubtitleConcurrency:    getenvInt("NATS_SUBTITLE_REQUEST_CONCURRENCY", 1),
			FetchTimeout:           getenvDuration("NATS_FETCH_TIMEOUT", 5*time.Second),
			AckWait:                getenvDuration("NATS_ACK_WAIT", 30*time.Second),
			AckProgressInterval:    getenvDuration("NATS_ACK_PROGRESS_INTERVAL", 10*time.Second),
		},
		Localization: LocalizationConfig{
			SupportedLocales:     normalizeLocales(getenvSlice("SUPPORTED_LOCALES", locale.SupportedCodes())),
			DefaultLocale:        normalizeLocale(getenv("DEFAULT_LOCALE", locale.Default)),
			NormalizationVersion: getenvInt("NORMALIZATION_VERSION", 1),
			GlossaryVersion:      getenv("GLOSSARY_VERSION", "v1"),
			MaxTextLength:        getenvInt("MAX_TEXT_LENGTH", 5000),
			SubtitleJobTimeout:   getenvDuration("SUBTITLE_JOB_TIMEOUT", 15*time.Minute),
			SpeechMinConfidence:  getenvFloat("SPEECH_MIN_CONFIDENCE", 0.0),
		},
		Google: GoogleConfig{
			ProjectID:           getenv("GOOGLE_CLOUD_PROJECT", ""),
			TranslateLocation:   getenv("GOOGLE_CLOUD_LOCATION", "global"),
			TranslateModel:      getenv("GOOGLE_TRANSLATE_MODEL", "general/nmt"),
			SpeechLocation:      getenv("GOOGLE_SPEECH_LOCATION", "asia-southeast1"),
			SpeechEndpoint:      getenv("GOOGLE_SPEECH_ENDPOINT", ""),
			SpeechModel:         getenv("GOOGLE_SPEECH_MODEL", "chirp_2"),
			SpeechStagingBucket: getenv("GOOGLE_SPEECH_STAGING_BUCKET", ""),
			GlossaryBucket:      getenv("GOOGLE_GLOSSARY_BUCKET", ""),
		},
		S3: S3Config{
			Endpoint:         getenv("S3_ENDPOINT", ""),
			Region:           getenv("S3_REGION", "ap-south-1"),
			AccessKeyID:      getenv("S3_ACCESS_KEY_ID", ""),
			SecretAccessKey:  getenv("S3_SECRET_ACCESS_KEY", ""),
			MediaBucket:      getenv("S3_MEDIA_BUCKET", ""),
			VideoInputBucket: getenv("S3_VIDEO_INPUT_BUCKET", getenv("S3_MEDIA_BUCKET", "")),
			UsePathStyle:     getenvBool("S3_USE_PATH_STYLE", false),
			MediaCDNDomain:   getenv("MEDIA_CDN_DOMAIN", ""),
		},
		VideoService: VideoServiceConfig{
			URL:     getenv("VIDEO_SERVICE_URL", ""),
			Timeout: getenvDuration("VIDEO_SERVICE_TIMEOUT", 10*time.Second),
		},
	}
	return cfg, cfg.Validate()
}

func (c *Config) Validate() error {
	if c.Database.URL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if len(c.Localization.SupportedLocales) == 0 {
		return fmt.Errorf("SUPPORTED_LOCALES is required")
	}
	if c.Localization.DefaultLocale == "" {
		return fmt.Errorf("DEFAULT_LOCALE is required")
	}
	if c.Localization.MaxTextLength <= 0 {
		return fmt.Errorf("MAX_TEXT_LENGTH must be positive")
	}
	if len(c.NATS.Servers) > 0 && strings.TrimSpace(c.NATS.AuthToken) == "" {
		return fmt.Errorf("NATS_AUTH_TOKEN is required when NATS_SERVERS is configured")
	}
	return nil
}

func Addr(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func databaseURL() string {
	if value := os.Getenv("DATABASE_URL"); value != "" {
		return value
	}
	host := getenv("DB_HOST", "localhost")
	port := getenv("DB_PORT", "5432")
	user := getenv("DB_USER", "vihi")
	password := getenv("DB_PASSWORD", "vihi")
	name := getenv("DB_NAME", "vihi_localization_db")
	sslmode := getenv("DB_SSLMODE", "disable")
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   net.JoinHostPort(host, port),
		Path:   name,
	}
	q := u.Query()
	q.Set("sslmode", sslmode)
	u.RawQuery = q.Encode()
	return u.String()
}

func normalizeLocales(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		locale := normalizeLocale(value)
		if locale == "" {
			continue
		}
		if _, ok := seen[locale]; ok {
			continue
		}
		seen[locale] = struct{}{}
		out = append(out, locale)
	}
	return out
}

func normalizeLocale(value string) string {
	return locale.Normalize(value, "")
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	if value := os.Getenv(key); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}

func getenvBool(key string, fallback bool) bool {
	if value := os.Getenv(key); value != "" {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "true", "yes", "y":
			return true
		case "0", "false", "no", "n":
			return false
		}
	}
	return fallback
}

func getenvFloat(key string, fallback float64) float64 {
	if value := os.Getenv(key); value != "" {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
			return parsed
		}
	}
	return fallback
}

func getenvDuration(key string, fallback time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if parsed, err := time.ParseDuration(value); err == nil {
			return parsed
		}
	}
	return fallback
}

func getenvSlice(key string, fallback []string) []string {
	if value := os.Getenv(key); value != "" {
		parts := strings.Split(value, ",")
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return fallback
}
