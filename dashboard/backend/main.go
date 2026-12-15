package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/microsoft/go-mssqldb"
)

type config struct {
	SQLHost, SQLPort, SQLDatabase, SQLUser, SQLPass, SQLEncrypt, SQLTrustCert string
	HTTPAddr                                                                  string
	DefaultLineTarget                                                         int64
	DefaultTargetTotal                                                        int64
	WorkHours                                                                 float64 // jam kerja per hari untuk target = target/jam x jam
	GCCAPIBase                                                                string
	GCCAPIKey                                                                 string
}

type app struct {
	cfg config
	db  *sql.DB
}

func getEnv(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func loadDotEnv() {
	candidates := []string{".env", "../.env", "../../.env", "../../../.env"}
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, val, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			val = strings.TrimSpace(val)
			if key == "" {
				continue
			}
			if _, exists := os.LookupEnv(key); !exists {
				_ = os.Setenv(key, val)
			}
		}
		slog.Info("loaded env file", "path", p)
		return
	}
}

func readConfig() (config, error) {
	cfg := config{
		SQLHost:            getEnv("SQL_HOST", "10.5.0.107"),
		SQLPort:            getEnv("SQL_PORT", "1433"),
		SQLDatabase:        getEnv("SQL_DATABASE", "sewingiot"),
		SQLUser:            os.Getenv("SQL_USERNAME"),
		SQLPass:            os.Getenv("SQL_PASSWORD"),
		SQLEncrypt:         getEnv("SQL_ENCRYPT", "disable"),
		SQLTrustCert:       getEnv("SQL_TRUST_CERT", "false"),
		HTTPAddr:           getEnv("DASHBOARD_HTTP_ADDR", ":8090"),
		DefaultLineTarget:  1300,
		DefaultTargetTotal: 3900,
		WorkHours:          8,
		GCCAPIBase:         getEnv("GCC_API_BASE", "http://10.8.18.60:7186"),
		GCCAPIKey:          getEnv("GCC_API_KEY", ""),
	}
	if v, err := strconv.ParseFloat(getEnv("DASHBOARD_WORK_HOURS", "8"), 64); err == nil && v > 0 && v <= 24 {
		cfg.WorkHours = v
	}
	if v, err := strconv.ParseInt(getEnv("DASHBOARD_DEFAULT_LINE_TARGET", "1300"), 10, 64); err == nil && v > 0 {
		cfg.DefaultLineTarget = v
	}
	if v, err := strconv.ParseInt(getEnv("DASHBOARD_TARGET_TOTAL", "3900"), 10, 64); err == nil && v > 0 {
		cfg.DefaultTargetTotal = v
	}
	if cfg.SQLUser == "" || cfg.SQLPass == "" {
		return cfg, errors.New("fill SQL_USERNAME and SQL_PASSWORD in environment first")
	}
	return cfg, nil
}

func (c config) dsn() string {
	u := url.URL{Scheme: "sqlserver", User: url.UserPassword(c.SQLUser, c.SQLPass), Host: net.JoinHostPort(c.SQLHost, c.SQLPort)}
	q := url.Values{}
	q.Set("database", c.SQLDatabase)
	q.Set("encrypt", c.SQLEncrypt)
	q.Set("TrustServerCertificate", c.SQLTrustCert)
	q.Set("connection timeout", "5")
	u.RawQuery = q.Encode()
	return u.String()
}

func parseDate(raw string) (string, error) {
	if raw == "" {
		return time.Now().In(time.FixedZone("WIB", 7*3600)).Format("2006-01-02"), nil
	}
	d, err := time.Parse("2006-01-02", raw)
	if err != nil || d.Format("2006-01-02") != raw {
		return "", errors.New("invalid date YYYY-MM-DD")
	}
	return raw, nil
}

func lineOrDefault(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "Line UNASSIGNED"
	}
	return s
}

func (a *app) withCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-SPV-PIN")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *app) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	err := a.db.PingContext(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"sql_connected": err == nil,
		"time_utc":      time.Now().UTC().Format(time.RFC3339),
	})
}

func defaultString(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func safePct(out, target int64) float64 {
	if target <= 0 {
		return 0
	}
	return float64(out) * 100 / float64(target)
}

// calcStatus = status pencapaian target (login ditampilkan terpisah lewat warna kartu).
func calcStatus(out, target int64, process string) string {
	if strings.TrimSpace(process) == "" {
		return "Unassigned"
	}
	p := safePct(out, target)
	if p < 75 {
		return "Critical"
	}
	if p < 100 {
		return "Behind target"
	}
	return "On target"
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	loadDotEnv()
	cfg, err := readConfig()
	if err != nil {
		slog.Error("config error", "error", err)
		os.Exit(1)
	}
	db, err := sql.Open("sqlserver", cfg.dsn())
	if err != nil {
		slog.Error("SQL open error", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(10 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := db.PingContext(ctx); err != nil {
		cancel()
		slog.Error("SQL ping error", "error", err)
		os.Exit(1)
	}
	cancel()

	a := &app{cfg: cfg, db: db}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", a.withCORS(a.healthz))
	mux.HandleFunc("GET /api/dashboard/summary", a.withCORS(a.summary))
	mux.HandleFunc("GET /api/dashboard/lines", a.withCORS(a.lines))
	mux.HandleFunc("GET /api/dashboard/machines", a.withCORS(a.machines))
	a.registerLocation(mux)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	slog.Info("dashboard backend running", "addr", cfg.HTTPAddr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
