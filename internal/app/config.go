package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Root                string
	Port                int
	DataDir             string
	DBFile              string
	DataFile            string
	EventsFile          string
	PhotoDir            string
	UnknownDir          string
	BackupDir           string
	BackupKeep          int
	MaxBody             int64
	EventMax            int
	MinScore            float64
	EdgeURL             string
	EdgeToken           string
	CORSOrigin          string
	NotifyInterval      time.Duration
	BackupIntervalHours float64
	LoginMaxFails       int
	LoginWindow         time.Duration
	AuthSecret          string
	SeedAdminLogin      string
	SeedAdminPassword   string
	SeedAdminMustChange bool
	SeedDemo            bool
	CookieSecure        bool
	RetEventsDays       int
	RetExternalDays     int
	RetSocialDays       int
	RetPhotoDays        int
	RetUnknownDays      int
	RetIntervalHours    int
	EdgeTimeoutMs       int
	PublicMax           int
	PublicWindow        time.Duration
	RaffleInterval      time.Duration
	DiscoverMinMs       int
	Version             string
	Commit              string
}

func envStr(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

func envFloat(k string, def float64) float64 {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return n
		}
	}
	return def
}

func envBool(k string, def bool) bool {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v == "1" || strings.EqualFold(v, "true")
	}
	return def
}

// defaultRoot: pasta do executável quando tem a cara de instalação (front ou
// data ao lado), senão o diretório atual.
func defaultRoot() string {
	if env := os.Getenv("APP_ROOT"); env != "" {
		return env
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if st, err := os.Stat(filepath.Join(dir, "front")); err == nil && st.IsDir() {
			return dir
		}
		if st, err := os.Stat(filepath.Join(dir, "data")); err == nil && st.IsDir() {
			return dir
		}
	}
	cwd, _ := os.Getwd()
	return cwd
}

func LoadConfig() Config {
	root := defaultRoot()
	dataDir := envStr("DATA_DIR", filepath.Join(root, "data"))
	cfg := Config{
		Root:                root,
		Port:                envInt("API_PORT", 3001),
		DataDir:             dataDir,
		DBFile:              envStr("DB_FILE", filepath.Join(dataDir, "painel.db")),
		DataFile:            envStr("DATA_FILE", filepath.Join(dataDir, "state.json")),
		EventsFile:          envStr("EVENTS_FILE", filepath.Join(dataDir, "events.jsonl")),
		PhotoDir:            envStr("PHOTO_DIR", filepath.Join(dataDir, "photos")),
		UnknownDir:          envStr("UNKNOWN_DIR", filepath.Join(filepath.Dir(envStr("DB_FILE", filepath.Join(dataDir, "painel.db"))), "unknown")),
		BackupDir:           envStr("BACKUP_DIR", filepath.Join(root, "backups")),
		BackupKeep:          envInt("BACKUP_KEEP", 7),
		MaxBody:             int64(envInt("MAX_BODY_BYTES", 2*1024*1024)),
		EventMax:            envInt("EVENT_MAX", 50000),
		MinScore:            envFloat("MIN_SCORE", 0.7),
		EdgeURL:             envStr("EDGE_URL", "http://localhost:"+strconv.Itoa(envInt("EDGE_PORT", 3002))),
		EdgeToken:           os.Getenv("EDGE_TOKEN"),
		CORSOrigin:          os.Getenv("CORS_ORIGIN"),
		NotifyInterval:      time.Duration(envInt("NOTIFY_INTERVAL_MS", 5*60*1000)) * time.Millisecond,
		BackupIntervalHours: envFloat("BACKUP_INTERVAL_HOURS", 24),
		LoginMaxFails:       envInt("LOGIN_MAX_FAILS", 5),
		LoginWindow:         time.Duration(envInt("LOGIN_WINDOW_MS", 5*60*1000)) * time.Millisecond,
		AuthSecret:          os.Getenv("AUTH_SECRET"),
		SeedAdminLogin:      envStr("SEED_ADMIN_LOGIN", "admin"),
		SeedAdminPassword:   os.Getenv("SEED_ADMIN_PASSWORD"),
		SeedAdminMustChange: envBool("SEED_ADMIN_MUST_CHANGE", false),
		SeedDemo:            os.Getenv("SEED_DEMO") != "0",
		CookieSecure:        envBool("COOKIE_SECURE", false),
		RetEventsDays:       envInt("RETENTION_EVENT_DAYS", 365),
		RetExternalDays:     envInt("RETENTION_EXTERNAL_DAYS", 365),
		RetSocialDays:       envInt("RETENTION_SOCIAL_DAYS", 0),
		RetPhotoDays:        envInt("RETENTION_PHOTO_DAYS", 0),
		RetUnknownDays:      envInt("RETENTION_UNKNOWN_DAYS", 30),
		RetIntervalHours:    envInt("RETENTION_INTERVAL_HOURS", 24),
		EdgeTimeoutMs:       envInt("EDGE_TIMEOUT_MS", 1500),
		PublicMax:           envInt("PUBLIC_MAX_HITS", 20),
		PublicWindow:        time.Duration(envInt("PUBLIC_WINDOW_MS", 10*60*1000)) * time.Millisecond,
		RaffleInterval:      time.Duration(envInt("RAFFLE_INTERVAL_MS", 60000)) * time.Millisecond,
		DiscoverMinMs:       envInt("DISCOVER_MIN_MS", 5000),
		Version:             envStr("APP_VERSION", "0.1.0"),
		Commit:              os.Getenv("GIT_COMMIT"),
	}
	if cfg.AuthSecret == "" {
		cfg.AuthSecret = loadOrCreateSecret(filepath.Join(dataDir, "auth.secret"))
	}
	return cfg
}
