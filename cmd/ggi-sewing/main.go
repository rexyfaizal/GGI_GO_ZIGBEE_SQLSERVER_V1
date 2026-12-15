package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"ggi.local/sewing-zigbee-sql/internal/snapshot"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	_ "github.com/microsoft/go-mssqldb"
)

type config struct {
	MQTTBroker, MQTTUser, MQTTPass, MQTTTopic, MQTTClientID                   string
	DeviceModels                                                              []string
	DeviceIEEE, DeviceFriendlyName                                            string // seed opsional (alat pertama)
	DeviceAliases                                                             map[string]bool
	SQLHost, SQLPort, SQLDatabase, SQLUser, SQLPass, SQLEncrypt, SQLTrustCert string
	HTTPAddr                                                                  string
	Coalesce, Retry                                                           time.Duration
}

func getEnv(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// loadDotEnv membaca .env sederhana (KEY=VALUE) tanpa dependency.
// Cari di CWD lalu parent (agar `go run` dari cmd/ggi-sewing tetap ketemu root .env).
func loadDotEnv() {
	candidates := []string{".env", "../.env", "../../.env"}
	var data []byte
	var err error
	for _, p := range candidates {
		data, err = os.ReadFile(p)
		if err == nil {
			slog.Info("loaded env file", "path", p)
			break
		}
	}
	if err != nil {
		return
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
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
}
func readConfig() (config, error) {
	friendly := getEnv("DEVICE_FRIENDLY_NAME", "GGI_SW_OUT_TEST_01")
	cfg := config{
		MQTTBroker: getEnv("MQTT_BROKER", "tcp://10.5.2.222:1883"), MQTTUser: os.Getenv("MQTT_USERNAME"), MQTTPass: os.Getenv("MQTT_PASSWORD"),
		MQTTTopic: getEnv("MQTT_TOPIC", "zigbee2mqtt/#"), MQTTClientID: getEnv("MQTT_CLIENT_ID", "ggi-sewing-go-01"),
		SQLHost: getEnv("SQL_HOST", "10.5.0.107"), SQLPort: getEnv("SQL_PORT", "1433"), SQLDatabase: getEnv("SQL_DATABASE", "sewingiot"),
		SQLUser: os.Getenv("SQL_USERNAME"), SQLPass: os.Getenv("SQL_PASSWORD"), SQLEncrypt: getEnv("SQL_ENCRYPT", "disable"),
		SQLTrustCert: getEnv("SQL_TRUST_CERT", "false"), HTTPAddr: getEnv("HTTP_ADDR", ":8087"), DeviceAliases: map[string]bool{},
		DeviceFriendlyName: friendly,
	}
	for _, m := range strings.Split(getEnv("DEVICE_MODEL", "GGI_SEWING_OUTPUT_C6"), ",") {
		m = strings.TrimSpace(m)
		if m != "" {
			cfg.DeviceModels = append(cfg.DeviceModels, m)
		}
	}
	if len(cfg.DeviceModels) == 0 {
		cfg.DeviceModels = []string{"GGI_SEWING_OUTPUT_C6"}
	}
	if raw := strings.TrimSpace(getEnv("DEVICE_IEEE", "0x10bda3fffe9ebbc4")); raw != "" {
		ieee, err := snapshot.NormalizeIEEE(raw)
		if err != nil {
			return cfg, err
		}
		cfg.DeviceIEEE = ieee
	}
	for _, alias := range strings.Split(getEnv("DEVICE_ALIASES", friendly+","+cfg.DeviceIEEE+",simon/"+friendly+",simon/"+cfg.DeviceIEEE), ",") {
		name := strings.TrimSpace(alias)
		if name != "" {
			cfg.DeviceAliases[name] = true
		}
	}
	if cfg.DeviceIEEE != "" {
		cfg.DeviceAliases[cfg.DeviceIEEE] = true
	}
	ms, _ := strconv.Atoi(getEnv("COALESCE_MS", "550"))
	if ms < 200 || ms > 15000 {
		return cfg, errors.New("COALESCE_MS must be 200..15000")
	}
	cfg.Coalesce = time.Duration(ms) * time.Millisecond
	sec, _ := strconv.Atoi(getEnv("RETRY_SECONDS", "5"))
	if sec < 1 || sec > 300 {
		return cfg, errors.New("RETRY_SECONDS must be 1..300")
	}
	cfg.Retry = time.Duration(sec) * time.Second
	if cfg.SQLUser == "" || cfg.SQLPass == "" || strings.HasPrefix(cfg.SQLUser, "ISI_") || strings.HasPrefix(cfg.SQLPass, "ISI_") {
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

type incoming struct {
	Topic string
	Data  []byte
	At    time.Time
}
type tracked struct {
	State           snapshot.State
	Topic           string
	LastReceived    time.Time
	RetryAfter      time.Time
	Dirty           bool
	LastSavedKey    string
	LastSavedAt     time.Time
	LastAuthKey     string
	LastAuthAt      time.Time
	LastAuthResult  int
	AuthEdgeAt      time.Time // auth_event baru (login request)
	AuthRFIDStable  string
	AuthRFIDSince   time.Time
	LastAuthEvent   int64
	ActiveProcessID int64
}

type service struct {
	cfg           config
	db            *sql.DB
	client        mqtt.Client
	rx            chan incoming
	devices       *deviceRegistry
	mqttReady     atomic.Bool
	processed     atomic.Uint64
	lastSQLResult atomic.Value
	lastAuth      atomic.Value
}

func (s *service) isDeviceTopic(topic string) bool {
	if !strings.HasPrefix(topic, "zigbee2mqtt/") {
		return false
	}
	if strings.Contains(topic, "/bridge/") || strings.HasSuffix(topic, "/bridge") {
		return false
	}
	if strings.Contains(topic, "/set") || strings.Contains(topic, "/availability") || strings.Contains(topic, "/get") {
		return false
	}
	parts := strings.Split(topic, "/")
	if len(parts) < 2 {
		return false
	}
	return s.devices.allowTopic(topic)
}

func authSetTopic(stateTopic string) string {
	t := strings.TrimSuffix(stateTopic, "/")
	if strings.HasSuffix(t, "/set") {
		return t
	}
	return t + "/set"
}

func (s *service) authSetTopicPrimary(stateTopic string) string {
	// Per-alat: /set mengikuti topic state alat itu (jangan kunci ke satu DEVICE_SET_TOPIC).
	return authSetTopic(stateTopic)
}

// endpointSetTopic: zigbee2mqtt/.../set → zigbee2mqtt/.../13/set (direct ZCL write ke EP auth)
func endpointSetTopic(setTopic string, ep int) string {
	base := strings.TrimSuffix(strings.TrimSpace(setTopic), "/set")
	if base == "" {
		return setTopic
	}
	return fmt.Sprintf("%s/%d/set", base, ep)
}

type authProcItem struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (s *service) publishAuth(stateTopic string, allow bool, nik, nama, proses, woNo string, procOutputs []int64, procTargets []float64, procList []authProcItem) error {
	if s.client == nil || !s.client.IsConnected() {
		return errors.New("mqtt not connected")
	}
	// 1) unlock via login_status (converter — sudah terbukti jalan)
	// 2) identity via Z2M direct "write" ke cluster 0xFC10 EP13
	//    (bypass converter string write yang sering skip/gagal; tanpa restart Docker)
	type authPayload struct {
		Nik          string         `json:"nik,omitempty"`
		OperatorName string         `json:"operator_name,omitempty"`
		ProcessName  string         `json:"process_name,omitempty"`
		WoNo         string         `json:"wo_no,omitempty"`
		ProcList     []authProcItem `json:"proc_list,omitempty"`
		ProcOutputs  []int64        `json:"proc_outputs,omitempty"`
		ProcTargets  []float64      `json:"proc_targets,omitempty"`
		LoginStatus  int            `json:"login_status"`
	}
	topic := s.authSetTopicPrimary(stateTopic)
	publishJSON := func(to string, body any) error {
		payload, _ := json.Marshal(body)
		token := s.client.Publish(to, 1, false, payload)
		if !token.WaitTimeout(2000 * time.Millisecond) {
			return errors.New("mqtt publish auth timeout")
		}
		return token.Error()
	}

	if !allow {
		if err := publishJSON(topic, authPayload{LoginStatus: 0}); err != nil {
			return err
		}
		slog.Info("AUTH published", "topic", topic, "login_status", 0)
		return nil
	}

	// Device WiFi langsung (MQTT tanpa Zigbee2MQTT): kirim 1 JSON lengkap ke /set
	// proc_list = nama proses penuh (tanpa batas 56 char Zigbee).
	if isWifiTopic(stateTopic) {
		if err := publishJSON(topic, authPayload{
			LoginStatus:  1,
			Nik:          nik,
			OperatorName: nama,
			ProcessName:  proses,
			WoNo:         woNo,
			ProcList:     procList,
			ProcOutputs:  procOutputs,
			ProcTargets:  procTargets,
		}); err != nil {
			return err
		}
		slog.Info("AUTH WiFi published", "topic", topic, "login_status", 1, "nik", nik, "nama", nama, "wo", woNo, "proc_list", len(procList), "proc_outputs", procOutputs, "proc_targets", procTargets)
		return nil
	}

	if err := publishJSON(topic, authPayload{LoginStatus: 1}); err != nil {
		return err
	}
	slog.Info("AUTH unlock published", "topic", topic, "login_status", 1)

	// Direct ZCL write identity (CHAR_STR type=66) — kirim 1 atribut per paket
	// agar setiap frame Zigbee jauh di bawah batas MTU (~66 byte).
	type zclAttr struct {
		Value string `json:"value"`
		Type  int    `json:"type"`
	}
	epTopic := endpointSetTopic(topic, 13)
	writeSingle := func(attrID, label, val string) {
		val = strings.TrimSpace(val)
		if val == "" {
			return
		}
		if len(val) > 56 {
			val = val[:56]
		}
		body := map[string]any{
			"write": map[string]any{
				"cluster": 0xFC10,
				"payload": map[string]zclAttr{
					attrID: {Value: val, Type: 66},
				},
			},
		}
		if err := publishJSON(epTopic, body); err != nil {
			slog.Warn("AUTH identity write failed", "topic", epTopic, "attr", label, "err", err)
		}
	}
	writeSingle("2", "nik", nik)
	writeSingle("4", "nama", nama)
	writeSingle("5", "proses", proses)
	slog.Info("AUTH identity write published", "topic", epTopic, "nik", nik, "nama", nama, "proses", proses)

	// Jangan publish /set login_status lagi — convertSet ulang sering nulis echo 0
	// dan bikin ESP logout setelah ALLOW. Identity sudah lewat direct write.
	slog.Info("AUTH published", "topic", topic, "login_status", 1, "nik", nik, "nama", nama)
	return nil
}

func (s *service) todayOutputsByProcess(ctx context.Context, nik string, procIDs []int64) []int64 {
	byProc := map[int64]int64{}
	var totalAll int64
	rows, err := s.db.QueryContext(ctx, `
SELECT COALESCE(SmvProcessID, 0), COALESCE(SUM(QtyDelta), 0)
  FROM dbo.Zigbee_OutputLog
 WHERE NIK = @nik
   AND RecordStatus = 'ACCEPTED'
   AND EventTimeUtc >= DATEADD(HOUR, -7, CAST(CAST(DATEADD(HOUR, 7, SYSUTCDATETIME()) AS DATE) AS DATETIME2(3)))
 GROUP BY COALESCE(SmvProcessID, 0)`, sql.Named("nik", nik))
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var pid, qty int64
			if rows.Scan(&pid, &qty) == nil {
				byProc[pid] = qty
				totalAll += qty
			}
		}
	}
	if len(procIDs) == 0 {
		return []int64{totalAll}
	}
	out := make([]int64, len(procIDs))
	for i, pid := range procIDs {
		out[i] = byProc[pid]
	}
	return out
}

func (s *service) employeeExists(ctx context.Context, rfid string) (bool, string, string, string, int64, []int64, []float64, []authProcItem, string, error) {
	var nik, name, bagian, woNo sql.NullString
	err := s.db.QueryRowContext(ctx, `
SELECT TOP (1)
       LTRIM(RTRIM(e.nik)),
       LTRIM(RTRIM(e.name)),
       LTRIM(RTRIM(e.bagian)),
       LTRIM(RTRIM(w.WoNo))
  FROM dbo.employee e
  LEFT JOIN dbo.Zigbee_LineOperator o ON o.NIK = LTRIM(RTRIM(e.nik)) AND o.ValidToUtc IS NULL
  LEFT JOIN dbo.Zigbee_LineWO w ON w.LineID = o.LineID AND w.ValidToUtc IS NULL
 WHERE LTRIM(RTRIM(e.rfid_no))=@rfid`, sql.Named("rfid", rfid)).Scan(&nik, &name, &bagian, &woNo)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", "", "", 0, nil, nil, nil, "", nil
	}
	if err != nil {
		return false, "", "", "", 0, nil, nil, nil, "", err
	}

	type opProc struct {
		ID     int64
		Name   string
		Target float64
	}
	var procs []opProc
	rows, err := s.db.QueryContext(ctx, `
SELECT p.SmvProcessID, LTRIM(RTRIM(p.NamaProses)), COALESCE(p.TargetPerHour, 0)
  FROM dbo.Zigbee_OperatorProcess p
 WHERE p.NIK = @nik AND p.ValidToUtc IS NULL
 ORDER BY p.ValidFromUtc, p.ID`, sql.Named("nik", nik.String))
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var p opProc
			var tgt sql.NullFloat64
			if err := rows.Scan(&p.ID, &p.Name, &tgt); err == nil && p.ID > 0 {
				if tgt.Valid {
					p.Target = tgt.Float64
				}
				procs = append(procs, p)
			}
		}
	}

	wo := strings.TrimSpace(woNo.String)
	if len(procs) > 0 {
		// List penuh untuk WiFi MQTT (JSON). Zigbee tetap pakai string pendek di bawah.
		procList := make([]authProcItem, 0, len(procs))
		procIDs := make([]int64, 0, len(procs))
		procTgts := make([]float64, 0, len(procs))
		for _, p := range procs {
			procList = append(procList, authProcItem{ID: p.ID, Name: strings.TrimSpace(p.Name)})
			procIDs = append(procIDs, p.ID)
			procTgts = append(procTgts, p.Target)
		}

		// Batas 1 frame ZCL CHAR_STR <= 56 karakter agar tidak kena MTU limit Zigbee.
		// Prefix "WO <wo> " cukup di item pertama; firmware Zigbee pakai WO yang sama.
		const maxZclStr = 56
		parts := make([]string, 0, len(procs))
		woPrefix := ""
		if wo != "" {
			woPrefix = "WO " + wo + " "
		}
		overhead := len(woPrefix) + (len(procs) - 1) // '|'
		for _, p := range procs {
			overhead += len(fmt.Sprintf("%d:", p.ID))
		}
		perName := 20
		if avail := maxZclStr - overhead; avail > 0 && len(procs) > 0 {
			perName = avail / len(procs)
			if perName < 6 {
				perName = 6
			}
		}

		totalLen := 0
		for i, p := range procs {
			pname := strings.TrimSpace(p.Name)
			if len(pname) > perName {
				pname = strings.TrimSpace(pname[:perName])
			}
			label := pname
			if i == 0 && woPrefix != "" {
				label = woPrefix + pname
			}
			entry := fmt.Sprintf("%d:%s", p.ID, label)
			addLen := len(entry)
			if len(parts) > 0 {
				addLen++ // '|'
			}
			if totalLen+addLen > maxZclStr && len(parts) > 0 {
				break
			}
			if len(entry) > maxZclStr {
				entry = entry[:maxZclStr]
			}
			parts = append(parts, entry)
			totalLen += addLen
		}
		procOuts := s.todayOutputsByProcess(ctx, nik.String, procIDs)
		return true, nik.String, name.String, strings.Join(parts, "|"), procs[0].ID, procOuts, procTgts, procList, wo, nil
	}

	displayProses := formatDisplayProcess(wo, "", bagian.String)
	procOuts := s.todayOutputsByProcess(ctx, nik.String, nil)
	return true, nik.String, name.String, displayProses, 0, procOuts, nil, nil, wo, nil
}

func formatDisplayProcess(woNo, namaProses, bagian string) string {
	woNo = strings.TrimSpace(woNo)
	namaProses = strings.TrimSpace(namaProses)
	bagian = strings.TrimSpace(bagian)
	switch {
	case woNo != "" && namaProses != "":
		return "WO " + woNo + " " + namaProses
	case woNo != "":
		return "WO " + woNo
	case namaProses != "":
		return namaProses
	default:
		return bagian
	}
}

// noteAuthEdge mendeteksi auth_event baru dari alat:
// - auth_action=0 -> logout=true (kartu dilepas)
// - auth_action=2 -> switchProcID > 0 (tombol ganti proses D6 ditekan)
// - auth_action=1 -> login request baru
func (s *service) noteAuthEdge(t *tracked, p snapshot.Partial) (logout bool, switchProcID int64) {
	// auth_event naik = request baru dari custom command (bukan AI auth_request).
	if p.AuthEvent == nil || p.AuthAction == nil {
		return false, 0
	}
	if *p.AuthEvent == t.LastAuthEvent {
		return false, 0
	}
	if *p.AuthAction == 0 {
		t.LastAuthEvent = *p.AuthEvent
		t.AuthEdgeAt = time.Time{}
		return true, 0
	}
	if *p.AuthAction == 2 {
		t.LastAuthEvent = *p.AuthEvent
		if p.RFIDUser != nil {
			if id, err := strconv.ParseInt(strings.TrimSpace(*p.RFIDUser), 10, 64); err == nil && id > 0 {
				return false, id
			}
		}
		return false, 0
	}
	if *p.AuthAction != 1 {
		return false, 0
	}
	// Debounce double report (attr + cmd / dup MQTT) dalam 500ms
	if time.Since(t.AuthEdgeAt) < 500*time.Millisecond && t.LastAuthEvent != 0 {
		t.LastAuthEvent = *p.AuthEvent
		return false, 0
	}
	t.LastAuthEvent = *p.AuthEvent
	t.AuthEdgeAt = time.Now()
	t.AuthRFIDStable = ""
	t.AuthRFIDSince = time.Time{}
	slog.Info("AUTH request edge detected", "topic", t.Topic, "auth_event", t.LastAuthEvent)
	return false, 0
}

// handleLogout: total terakhir masih milik operator yang login, jadi disimpan dulu
// dengan login=1; setelah itu status jadi logout dan snapshot logout menyusul.
func (s *service) handleLogout(ctx context.Context, t *tracked) {
	if t.State.HasLogin && t.State.Login == 1 && t.State.Saveable() {
		if err := s.process(ctx, t); err != nil {
			slog.Error("SQL snapshot sebelum logout gagal", "error", err)
		}
	}
	t.State.Login = 0
	t.State.HasLogin = true
	t.ActiveProcessID = 0
	t.Dirty = true
	slog.Info("LOGOUT dari alat (kartu dilepas)", "rfid", t.State.RFIDCode, "total", t.State.Total)
}

func (s *service) handleProcessSwitch(ctx context.Context, t *tracked, newProcID int64) {
	if newProcID <= 0 || newProcID == t.ActiveProcessID {
		return
	}
	if t.State.HasLogin && t.State.Login == 1 && t.State.Saveable() {
		if err := s.process(ctx, t); err != nil {
			slog.Error("SQL snapshot sebelum ganti proses gagal", "error", err)
		}
	}
	oldID := t.ActiveProcessID
	t.ActiveProcessID = newProcID
	slog.Info("PROC SWITCH dari alat (tombol D6)", "topic", t.Topic, "from_process", oldID, "to_process", newProcID)
}

func (s *service) processAuth(ctx context.Context, t *tracked) error {
	if !t.State.WaitingAuth() {
		return nil
	}
	if t.AuthEdgeAt.IsZero() || time.Since(t.AuthEdgeAt) > 20*time.Second {
		return nil
	}
	rfid, err := t.State.PendingRFID()
	if err != nil {
		return nil
	}
	if rfid != t.AuthRFIDStable {
		t.AuthRFIDStable = rfid
		t.AuthRFIDSince = time.Now()
		return nil
	}
	if time.Since(t.AuthRFIDSince) < 80*time.Millisecond {
		return nil
	}
	key := "req:" + rfid
	if key == t.LastAuthKey && time.Since(t.LastAuthAt) < 8*time.Second {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ok, nik, nama, proses, firstProcID, procOutputs, procTargets, procList, woNo, err := s.employeeExists(ctx, rfid)
	if err != nil {
		return err
	}
	if err := s.publishAuth(t.Topic, ok, nik, nama, proses, woNo, procOutputs, procTargets, procList); err != nil {
		return err
	}
	t.LastAuthKey = key
	t.LastAuthAt = time.Now()
	t.AuthEdgeAt = time.Time{}
	// Setelah ALLOW, anggap login+RFID siap untuk SQL snapshot berikutnya.
	if ok {
		t.State.Login = 1
		t.State.HasLogin = true
		t.State.RFIDCode = rfid
		t.State.HasRFID = true
		t.ActiveProcessID = firstProcID
	} else {
		t.State.Login = 0
		t.State.HasLogin = true
		t.ActiveProcessID = 0
	}
	t.Dirty = true
	t.State.AuthAction = 0
	setTo := s.authSetTopicPrimary(t.Topic)
	devName := topicTail(t.Topic)
	if ok {
		t.LastAuthResult = 1
		s.lastAuth.Store("ALLOW " + devName + " " + rfid + " " + nik + " " + nama)
		slog.Info("AUTH ALLOW", "device", devName, "rfid", rfid, "nik", nik, "nama", nama, "proses", proses, "set", setTo)
	} else {
		t.LastAuthResult = 0
		s.lastAuth.Store("DENY " + devName + " " + rfid)
		slog.Warn("AUTH DENY — RFID not in dbo.employee", "device", devName, "rfid", rfid, "set", setTo)
	}
	return nil
}

func (s *service) process(ctx context.Context, t *tracked) error {
	if !t.State.Saveable() {
		return nil
	}
	ieee := s.devices.ieeeForTopic(t.Topic)
	if ieee == "" {
		return fmt.Errorf("IEEE belum diketahui untuk topic %s (tunggu bridge/devices)", t.Topic)
	}
	rfid := ""
	if t.State.Login == 1 {
		var err error
		if rfid, err = t.State.RFID(); err != nil {
			return err
		}
	}
	key := fmt.Sprintf("%s/%d/%d/%s/%d", ieee, t.State.Total, t.State.Login, rfid, t.ActiveProcessID)
	if key == t.LastSavedKey && time.Since(t.LastSavedAt) < 20*time.Second {
		t.Dirty = false
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var status string
	var qty int64
	friendly := topicTail(t.Topic)
	var activeProc any
	if t.ActiveProcessID > 0 {
		activeProc = t.ActiveProcessID
	}
	// Named parameters are handled by go-mssqldb; never interpolate RFID or passwords into SQL.
	row := s.db.QueryRowContext(ctx, `EXEC dbo.usp_Zigbee_SaveSnapshotV2
    @DeviceIEEE=@dev,@FriendlyName=@name,@SourceTopic=@topic,
    @OutputTotal=@total,@Login=@login,@RFID=@rfid,@ActiveProcessID=@activeProc`,
		sql.Named("dev", ieee),
		sql.Named("name", friendly),
		sql.Named("topic", t.Topic),
		sql.Named("total", t.State.Total),
		sql.Named("login", t.State.Login),
		sql.Named("rfid", rfid),
		sql.Named("activeProc", activeProc))
	if err := row.Scan(&status, &qty); err != nil {
		return err
	}
	t.LastSavedKey = key
	t.LastSavedAt = time.Now()
	t.Dirty = false
	s.processed.Add(1)
	s.lastSQLResult.Store(friendly + " " + status)
	slog.Info("SQL snapshot", "device", ieee, "name", friendly, "rfid", rfid, "login", t.State.Login, "total", t.State.Total, "delta", qty, "result", status)
	return nil
}

func (s *service) getTracked(states map[string]*tracked, topic string) *tracked {
	key := s.devices.trackKey(topic)
	st := states[key]
	if st == nil {
		st = &tracked{}
		states[key] = st
	}
	return st
}

func (s *service) runWorker(ctx context.Context) {
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()
	states := map[string]*tracked{}
	for {
		select {
		case <-ctx.Done():
			return
		case in := <-s.rx:
			p, err := snapshot.Parse(in.Data)
			if err != nil {
				slog.Warn("Skip invalid zigbee payload", "topic", in.Topic, "error", err)
				continue
			}
			st := s.getTracked(states, in.Topic)
			st.Topic = in.Topic
			logout, switchProcID := s.noteAuthEdge(st, p)
			if switchProcID > 0 {
				// Jangan timpa RFIDCode dengan ID proses dari payload "2|<id>"
				p.RFIDUser = nil
				p.AuthAction = nil
			}
			st.State.Merge(p)
			st.LastReceived = in.At
			st.Dirty = true
			if logout {
				s.handleLogout(ctx, st)
			}
			if switchProcID > 0 {
				s.handleProcessSwitch(ctx, st, switchProcID)
			}
			if err := s.processAuth(ctx, st); err != nil {
				slog.Error("AUTH failed; will retry", "topic", in.Topic, "error", err)
			}
		case <-ticker.C:
			for _, st := range states {
				if st.State.WaitingAuth() {
					if err := s.processAuth(ctx, st); err != nil {
						slog.Error("AUTH retry failed", "topic", st.Topic, "error", err)
					}
				}
				if !st.Dirty || !st.State.Saveable() {
					continue
				}
				if time.Since(st.LastReceived) < s.cfg.Coalesce || time.Now().Before(st.RetryAfter) {
					continue
				}
				if err := s.process(ctx, st); err != nil {
					slog.Error("SQL snapshot failed; will retry", "topic", st.Topic, "error", err)
					st.RetryAfter = time.Now().Add(s.cfg.Retry)
				} else {
					st.RetryAfter = time.Time{}
				}
			}
		}
	}
}
func (s *service) startMQTT() {
	clientID := fmt.Sprintf("%s-%d", s.cfg.MQTTClientID, os.Getpid())
	opts := mqtt.NewClientOptions().AddBroker(s.cfg.MQTTBroker).SetClientID(clientID)
	opts.SetUsername(s.cfg.MQTTUser)
	opts.SetPassword(s.cfg.MQTTPass)
	opts.SetCleanSession(true)
	opts.SetAutoReconnect(true)
	opts.SetConnectRetry(true)
	opts.SetConnectRetryInterval(5 * time.Second)
	opts.SetOrderMatters(false)
	opts.SetKeepAlive(30 * time.Second)
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) { s.mqttReady.Store(false); slog.Warn("MQTT disconnected", "error", err) })
	opts.SetOnConnectHandler(func(client mqtt.Client) {
		s.mqttReady.Store(true)
		token := client.Subscribe(s.cfg.MQTTTopic, 1, func(_ mqtt.Client, m mqtt.Message) {
			topic := m.Topic()
			// Daftar device dari Z2M (retained OK) — sumber utama multi-alat.
			if strings.HasSuffix(topic, "/bridge/devices") {
				n := s.devices.updateFromBridge(m.Payload())
				if n > 0 || m.Retained() {
					slog.Info("bridge devices synced", "topic", topic, "sewing_devices", s.devices.count(), "new", n)
				}
				return
			}
			if !s.isDeviceTopic(topic) {
				return
			}
			if m.Retained() {
				slog.Info("Skip retained MQTT snapshot (not fresh)", "topic", topic)
				return
			}
			in := incoming{Topic: topic, Data: append([]byte(nil), m.Payload()...), At: time.Now()}
			select {
			case s.rx <- in:
			default:
				slog.Error("MQTT processing queue full; state snapshot may be delayed (next lifetime report can recover cumulative count)")
			}
		})
		if !token.WaitTimeout(10*time.Second) || token.Error() != nil {
			slog.Error("MQTT subscribe failed", "error", token.Error())
		} else {
			slog.Info("MQTT subscribed", "topic", s.cfg.MQTTTopic, "models", strings.Join(s.cfg.DeviceModels, ","), "seed_devices", s.devices.count())
		}
	})
	s.client = mqtt.NewClient(opts)
	token := s.client.Connect()
	if !token.WaitTimeout(20 * time.Second) {
		slog.Warn("MQTT initial connection pending; will retry")
	} else if token.Error() != nil {
		slog.Warn("MQTT initial connection error", "error", token.Error())
	}
}
func (s *service) startHTTP(ctx context.Context) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		sqlCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		dbErr := s.db.PingContext(sqlCtx)
		mqttOK := s.mqttReady.Load()
		status := http.StatusOK
		if dbErr != nil || !mqttOK {
			status = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		last, _ := s.lastSQLResult.Load().(string)
		auth, _ := s.lastAuth.Load().(string)
		devs := s.devices.list()
		items := make([]map[string]string, 0, len(devs))
		for _, d := range devs {
			items = append(items, map[string]string{"ieee": d.IEEE, "name": d.FriendlyName, "model": d.Model})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"mqtt_connected":      mqttOK,
			"sql_connected":       dbErr == nil,
			"sql_host":            s.cfg.SQLHost + ":" + s.cfg.SQLPort,
			"database":            s.cfg.SQLDatabase,
			"device_models":       s.cfg.DeviceModels,
			"devices":             items,
			"device_count":        len(items),
			"processed_snapshots": s.processed.Load(),
			"last_result":         last,
			"last_auth":           auth,
			"time_utc":            time.Now().UTC().Format(time.RFC3339),
		})
	})
	mux.HandleFunc("GET /api/v1/summary", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		date := strings.TrimSpace(q.Get("date"))
		if date == "" {
			date = time.Now().In(time.FixedZone("WIB", 7*3600)).Format("2006-01-02")
		}
		d, err := time.Parse("2006-01-02", date)
		if err != nil || d.Format("2006-01-02") != date {
			http.Error(w, "invalid date YYYY-MM-DD", 400)
			return
		}
		wo := strings.TrimSpace(q.Get("wo"))
		nik := strings.TrimSpace(q.Get("nik"))
		sessionCode := strings.TrimSpace(firstNonEmpty(q.Get("session_code"), q.Get("code_session")))
		lineID := 0
		if raw := strings.TrimSpace(q.Get("line_id")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				http.Error(w, "invalid line_id", 400)
				return
			}
			lineID = n
		}

		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		// line_id di response/filter = GccLineID (sama API GCC), bukan LineID lokal dashboard.
		rows, err := s.db.QueryContext(ctx, `
SELECT COALESCE(o.Factory, ''),
       COALESCE(MAX(COALESCE(NULLIF(p.GccLineID, 0), m.GccLineID)), 0),
       COALESCE(o.Proses, ''),
       COALESCE(o.NIK, ''),
       COALESCE(o.Nama, ''),
       COALESCE(o.WoNo, ''),
       COALESCE(MAX(p.CodeSession), ''),
       SUM(o.QtyDelta)
  FROM dbo.Zigbee_OutputLog o
  LEFT JOIN dbo.Zigbee_LineOperator lo
    ON lo.NIK = LTRIM(RTRIM(o.NIK)) AND lo.ValidToUtc IS NULL
  LEFT JOIN dbo.Zigbee_LineGccMap m
    ON m.LineID = lo.LineID
  LEFT JOIN dbo.Zigbee_OperatorProcess p
    ON p.NIK = LTRIM(RTRIM(o.NIK))
   AND p.ValidToUtc IS NULL
   AND (
        (o.SmvProcessID IS NOT NULL AND p.SmvProcessID = o.SmvProcessID)
     OR (o.SmvProcessID IS NULL AND LTRIM(RTRIM(p.NamaProses)) = LTRIM(RTRIM(o.Proses)))
       )
 WHERE o.RecordStatus = 'ACCEPTED'
   AND o.BusinessDateWIB = @date
   AND (@wo = '' OR LTRIM(RTRIM(COALESCE(o.WoNo, ''))) = @wo)
   AND (@nik = '' OR LTRIM(RTRIM(COALESCE(o.NIK, ''))) = @nik)
   AND (@line_id = 0 OR COALESCE(NULLIF(p.GccLineID, 0), m.GccLineID) = @line_id)
   AND (@session_code = '' OR LTRIM(RTRIM(COALESCE(p.CodeSession, ''))) = @session_code)
 GROUP BY o.Factory, o.Proses, o.NIK, o.Nama, o.WoNo
 ORDER BY o.Factory, o.Nama, o.Proses`,
			sql.Named("date", date),
			sql.Named("wo", wo),
			sql.Named("nik", nik),
			sql.Named("line_id", lineID),
			sql.Named("session_code", sessionCode),
		)
		if err != nil {
			slog.Error("summary query failed", "error", err)
			http.Error(w, "database unavailable", 503)
			return
		}
		defer rows.Close()
		type entry struct {
			Factory     string `json:"factory"`
			LineID      int64  `json:"line_id"`
			Process     string `json:"proses"`
			Nik         string `json:"nik"`
			Name        string `json:"nama"`
			Wo          string `json:"wo"`
			SessionCode string `json:"session_code"`
			Output      int64  `json:"total_pcs"`
		}
		items := make([]entry, 0)
		var total int64
		for rows.Next() {
			var x entry
			if err := rows.Scan(&x.Factory, &x.LineID, &x.Process, &x.Nik, &x.Name, &x.Wo, &x.SessionCode, &x.Output); err != nil {
				http.Error(w, "scan error", 500)
				return
			}
			items = append(items, x)
			total += x.Output
		}
		if err := rows.Err(); err != nil {
			http.Error(w, "query error", 500)
			return
		}
		filters := map[string]any{"date": date}
		if wo != "" {
			filters["wo"] = wo
		}
		if lineID > 0 {
			filters["line_id"] = lineID
		}
		if nik != "" {
			filters["nik"] = nik
		}
		if sessionCode != "" {
			filters["session_code"] = sessionCode
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tanggal_wib":        date,
			"filters":            filters,
			"total_accepted_pcs": total,
			"items":              items,
			"note":               "Only ACCEPTED; UNASSIGNED requires review. line_id = GccLineID. Optional filters: wo, line_id, nik, session_code",
		})
	})
	srv := &http.Server{Addr: s.cfg.HTTPAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		done, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(done)
	}()
	go func() {
		slog.Info("HTTP running", "addr", s.cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("HTTP server error", "error", err)
		}
	}()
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
		slog.Error("SQL DSN", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(10 * time.Minute)
	pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = db.PingContext(pingCtx)
	cancel()
	if err != nil {
		slog.Warn("SQL server not ready; runtime will retry", "host", cfg.SQLHost+":"+cfg.SQLPort, "error", err)
	} else {
		slog.Info("SQL Server connected", "host", cfg.SQLHost+":"+cfg.SQLPort, "database", cfg.SQLDatabase)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	reg := newDeviceRegistry(cfg.DeviceModels, cfg.DeviceAliases)
	reg.seed(cfg.DeviceIEEE, cfg.DeviceFriendlyName, cfg.DeviceModels[0])
	s := &service{cfg: cfg, db: db, rx: make(chan incoming, 1024), devices: reg}
	s.startHTTP(ctx)
	go s.runWorker(ctx)
	s.startMQTT()
	slog.Info("GGI Sewing Go service started (multi-device)", "models", strings.Join(cfg.DeviceModels, ","), "seed_ieee", cfg.DeviceIEEE, "seed_name", cfg.DeviceFriendlyName)
	<-ctx.Done()
	if s.client != nil {
		s.client.Disconnect(1000)
	}
	slog.Info("service stopped")
}
