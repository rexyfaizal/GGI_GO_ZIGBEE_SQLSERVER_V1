package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// registerLocation memasang endpoint menu Location (Line + plotting operator/device).
func (a *app) registerLocation(mux *http.ServeMux) {
	// Preflight CORS untuk semua path (POST + header X-SPV-PIN memicu OPTIONS).
	mux.HandleFunc("OPTIONS /", a.withCORS(func(http.ResponseWriter, *http.Request) {}))

	if spvPIN() == "" {
		slog.Warn("DASHBOARD_SPV_PIN kosong: menu Location terbuka tanpa PIN")
	}
	// Fokus saat ini: Line + Operator. Jika DASHBOARD_SPV_PIN diisi, semua endpoint Location wajib PIN.
	mux.HandleFunc("POST /api/location/verify", a.withCORS(a.locVerify))
	mux.HandleFunc("GET /api/location/lines", a.withCORS(a.locLines))
	mux.HandleFunc("POST /api/location/lines", a.withCORS(a.locLineCreate))
	mux.HandleFunc("POST /api/location/lines/{id}/type", a.withCORS(a.locLineTypeSet))
	mux.HandleFunc("DELETE /api/location/lines/{id}", a.withCORS(a.locLineDelete))
	mux.HandleFunc("GET /api/location/employees", a.withCORS(a.locEmployees))
	mux.HandleFunc("GET /api/location/lines/{id}/operators", a.withCORS(a.locOperators))
	mux.HandleFunc("POST /api/location/lines/{id}/operators", a.withCORS(a.locOperatorAdd))
	mux.HandleFunc("POST /api/location/lines/{id}/operators/import", a.withCORS(a.locOperatorsImport))
	mux.HandleFunc("POST /api/location/lines/{id}/operators/remove", a.withCORS(a.locOperatorRemove))

	// WO per line + proses per operator
	mux.HandleFunc("GET /api/location/wo", a.withCORS(a.locWO))
	mux.HandleFunc("GET /api/location/lines/{id}/wo", a.withCORS(a.locLineWO))
	mux.HandleFunc("POST /api/location/lines/{id}/wo", a.withCORS(a.locLineWOSet))
	mux.HandleFunc("GET /api/location/lines/{id}/processes", a.withCORS(a.locLineProcesses))
	mux.HandleFunc("POST /api/location/lines/{id}/operators/process", a.withCORS(a.locOperatorProcess))

	// Daftar / ganti kartu RFID karyawan (dbo.employee)
	mux.HandleFunc("GET /api/rfid/employees", a.withCORS(a.rfidEmployees))
	mux.HandleFunc("POST /api/rfid/assign", a.withCORS(a.rfidAssign))

	// Integrasi API GCC (mapping line + sync operator/proses/mesin/target)
	mux.HandleFunc("GET /api/location/gcc/lines", a.withCORS(a.locGccLines))
	mux.HandleFunc("GET /api/location/lines/{id}/gcc", a.withCORS(a.locLineGccGet))
	mux.HandleFunc("POST /api/location/lines/{id}/gcc", a.withCORS(a.locLineGccSet))
	mux.HandleFunc("GET /api/location/lines/{id}/gcc/wos", a.withCORS(a.locLineGccWOs))
	mux.HandleFunc("POST /api/location/lines/{id}/gcc/sync", a.withCORS(a.locLineGccSync))

	// Ditunda ke tahap berikutnya (handler masih ada, belum didaftarkan):
	//   locProcesses, locDevices, locAssign, locUnassign
}

// requireSPV: endpoint yang mengubah data wajib header X-SPV-PIN yang cocok dengan env DASHBOARD_SPV_PIN.
func spvPIN() string {
	return strings.TrimSpace(os.Getenv("DASHBOARD_SPV_PIN"))
}

func (a *app) requireSPV(w http.ResponseWriter, r *http.Request) bool {
	pin := spvPIN()
	if pin == "" {
		// PIN belum diaktifkan: menu Location terbuka tanpa PIN.
		return true
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-SPV-PIN")), []byte(pin)) != 1 {
		http.Error(w, "PIN SPV salah", http.StatusUnauthorized)
		return false
	}
	return true
}

func dbFail(w http.ResponseWriter, err error) {
	slog.Error("location query failed", "error", err)
	msg := "database error"
	if strings.Contains(err.Error(), "Invalid object name") {
		msg = "tabel Location belum dibuat: jalankan sql/06, 07, dan 08 di SSMS"
	}
	http.Error(w, msg, http.StatusServiceUnavailable)
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		http.Error(w, "body JSON tidak valid", http.StatusBadRequest)
		return false
	}
	return true
}

// likeArg membuang karakter wildcard dari input pengguna lalu membungkusnya untuk LIKE.
func likeArg(q string) string {
	q = strings.TrimSpace(q)
	q = strings.NewReplacer("%", "", "_", "", "[", "").Replace(q)
	if len(q) > 60 {
		q = q[:60]
	}
	return "%" + q + "%"
}

func nullStr(s string) sql.NullString {
	s = strings.TrimSpace(s)
	return sql.NullString{String: s, Valid: s != ""}
}

func (a *app) locVerify(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pin_required": spvPIN() != ""})
}

func normalizeLineType(raw string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OFFLINE":
		return "OFFLINE", true
	case "ASSEMBLING":
		return "ASSEMBLING", true
	default:
		return "", false
	}
}

func (a *app) locLines(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	rows, err := a.db.QueryContext(ctx, `
SELECT l.LineID, l.LineName, COALESCE(l.Factory,''), COALESCE(l.LineType,''),
       (SELECT COUNT_BIG(1) FROM dbo.Zigbee_LineOperator o
         WHERE o.LineID=l.LineID AND o.ValidToUtc IS NULL)
  FROM dbo.Zigbee_Line l
 WHERE l.Active=1
 ORDER BY l.LineName`)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer rows.Close()
	type item struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Factory  string `json:"factory"`
		LineType string `json:"line_type"`
		Assigned int64  `json:"assigned_operators"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.ID, &x.Name, &x.Factory, &x.LineType, &x.Assigned); err != nil {
			dbFail(w, err)
			return
		}
		items = append(items, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *app) locLineCreate(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	var req struct {
		Name     string `json:"name"`
		Factory  string `json:"factory"`
		LineType string `json:"line_type"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Factory = strings.TrimSpace(req.Factory)
	lt, ok := normalizeLineType(req.LineType)
	if req.Name == "" || len(req.Name) > 50 || len(req.Factory) > 100 {
		http.Error(w, "nama line wajib (maks 50 karakter), factory maks 100", http.StatusBadRequest)
		return
	}
	if !ok {
		http.Error(w, "jenis line wajib dipilih: OFFLINE atau ASSEMBLING", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	// Jika line dengan nama & factory yang sama pernah dihapus (Active=0), aktifkan kembali.
	res, err := a.db.ExecContext(ctx,
		`UPDATE dbo.Zigbee_Line SET Active=1, LineType=@t WHERE LineName=@n AND COALESCE(Factory,'')=@f AND Active=0`,
		sql.Named("n", req.Name), sql.Named("f", req.Factory), sql.Named("t", lt))
	if err != nil {
		dbFail(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reactivated": true})
		return
	}
	_, err = a.db.ExecContext(ctx,
		`INSERT INTO dbo.Zigbee_Line (LineName, Factory, LineType) VALUES (@n, @f, @t)`,
		sql.Named("n", req.Name), sql.Named("f", nullStr(req.Factory)), sql.Named("t", lt))
	if err != nil {
		if strings.Contains(err.Error(), "UQ_Zigbee_LineName") || strings.Contains(err.Error(), "duplicate key") {
			http.Error(w, "nama line sudah ada di factory ini", http.StatusConflict)
			return
		}
		dbFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// DELETE /api/location/lines/{id} -> nonaktifkan line (Active=0); histori output di Zigbee_OutputLog tetap aman.
func (a *app) locLineDelete(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || lineID <= 0 {
		http.Error(w, "line_id tidak valid", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback()

	_, _ = tx.ExecContext(ctx, `UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE LineID=@l AND ValidToUtc IS NULL`, sql.Named("l", lineID))
	_, _ = tx.ExecContext(ctx, `UPDATE dbo.Zigbee_LineOperator SET ValidToUtc=SYSUTCDATETIME() WHERE LineID=@l AND ValidToUtc IS NULL`, sql.Named("l", lineID))
	_, _ = tx.ExecContext(ctx, `UPDATE dbo.Zigbee_LineWO SET ValidToUtc=SYSUTCDATETIME() WHERE LineID=@l AND ValidToUtc IS NULL`, sql.Named("l", lineID))
	_, _ = tx.ExecContext(ctx, `DELETE FROM dbo.Zigbee_LineGccMap WHERE LineID=@l`, sql.Named("l", lineID))

	res, err := tx.ExecContext(ctx, `UPDATE dbo.Zigbee_Line SET Active=0 WHERE LineID=@l AND Active=1`, sql.Named("l", lineID))
	if err != nil {
		dbFail(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		http.Error(w, "line tidak ditemukan atau sudah nonaktif", http.StatusNotFound)
		return
	}
	if err := tx.Commit(); err != nil {
		dbFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "line_id": lineID})
}

func (a *app) locLineTypeSet(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, ok := lineIDFromPath(w, r)
	if !ok {
		return
	}
	var req struct {
		LineType string `json:"line_type"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	lt, valid := normalizeLineType(req.LineType)
	if !valid {
		http.Error(w, "jenis line wajib OFFLINE atau ASSEMBLING", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	res, err := a.db.ExecContext(ctx,
		`UPDATE dbo.Zigbee_Line SET LineType=@t WHERE LineID=@id AND Active=1`,
		sql.Named("t", lt), sql.Named("id", lineID))
	if err != nil {
		dbFail(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.Error(w, "line tidak ditemukan", http.StatusNotFound)
		return
	}
	slog.Info("line type updated", "line_id", lineID, "line_type", lt)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "line_type": lt})
}

func (a *app) locWO(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	like := likeArg(r.URL.Query().Get("q"))
	rows, err := a.db.QueryContext(ctx, `
SELECT TOP (50) wo_no, MAX(style), MAX(COALESCE(buyer,'')), MAX(COALESCE(item,'')), COUNT_BIG(1)
  FROM dbo.gcc_smv_process
 WHERE wo_no LIKE @q OR style LIKE @q OR buyer LIKE @q OR item LIKE @q
 GROUP BY wo_no
 ORDER BY MAX(id) DESC`, sql.Named("q", like))
	if err != nil {
		dbFail(w, err)
		return
	}
	defer rows.Close()
	type item struct {
		WO      string `json:"wo_no"`
		Style   string `json:"style"`
		Buyer   string `json:"buyer"`
		Item    string `json:"item"`
		Process int64  `json:"process_count"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.WO, &x.Style, &x.Buyer, &x.Item, &x.Process); err != nil {
			dbFail(w, err)
			return
		}
		items = append(items, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *app) locProcesses(w http.ResponseWriter, r *http.Request) {
	wo := strings.TrimSpace(r.PathValue("wo"))
	if wo == "" {
		http.Error(w, "wo kosong", http.StatusBadRequest)
		return
	}
	lineID, _ := strconv.Atoi(r.URL.Query().Get("line_id"))
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	rows, err := a.db.QueryContext(ctx, `
SELECT p.id, p.nama_proses, COALESCE(p.mesin,''), p.smv_minute, p.output_per_h,
       a.NIK, a.Nama, a.DeviceIEEE, a.TargetPerHour
  FROM dbo.gcc_smv_process p
  LEFT JOIN dbo.Zigbee_LineAssignment a
    ON a.SmvProcessID=p.id AND a.LineID=@line AND a.ValidToUtc IS NULL
 WHERE p.wo_no=@wo
 ORDER BY p.id`, sql.Named("wo", wo), sql.Named("line", lineID))
	if err != nil {
		dbFail(w, err)
		return
	}
	defer rows.Close()
	type item struct {
		ID           int64    `json:"id"`
		Process      string   `json:"nama_proses"`
		Machine      string   `json:"mesin"`
		SMV          *float64 `json:"smv_minute"`
		OutputPerH   *float64 `json:"output_per_h"`
		NIK          string   `json:"nik"`
		Name         string   `json:"nama"`
		DeviceIEEE   string   `json:"device_ieee"`
		TargetPerHou *float64 `json:"target_per_hour"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var x item
		var smv, oph, tgt sql.NullFloat64
		var nik, nama, dev sql.NullString
		if err := rows.Scan(&x.ID, &x.Process, &x.Machine, &smv, &oph, &nik, &nama, &dev, &tgt); err != nil {
			dbFail(w, err)
			return
		}
		if smv.Valid {
			x.SMV = &smv.Float64
		}
		if oph.Valid {
			x.OutputPerH = &oph.Float64
		}
		if tgt.Valid {
			x.TargetPerHou = &tgt.Float64
		}
		x.NIK, x.Name, x.DeviceIEEE = nik.String, nama.String, dev.String
		items = append(items, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"wo_no": wo, "line_id": lineID, "items": items})
}

func (a *app) locEmployees(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) < 2 {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := a.db.QueryContext(ctx, `
SELECT TOP (20) LTRIM(RTRIM(nik)), LTRIM(RTRIM(name)), COALESCE(LTRIM(RTRIM(bagian)),'')
  FROM dbo.employee
 WHERE LTRIM(RTRIM(name)) LIKE @q OR LTRIM(RTRIM(nik)) LIKE @q
 ORDER BY name`, sql.Named("q", likeArg(q)))
	if err != nil {
		dbFail(w, err)
		return
	}
	defer rows.Close()
	type item struct {
		NIK     string `json:"nik"`
		Name    string `json:"nama"`
		Section string `json:"bagian"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.NIK, &x.Name, &x.Section); err != nil {
			dbFail(w, err)
			return
		}
		items = append(items, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *app) locDevices(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := a.db.QueryContext(ctx, `
SELECT DeviceIEEE, COALESCE(FriendlyName,''), DATEADD(HOUR,7,LastSeenUtc)
  FROM dbo.Zigbee_DeviceState
 ORDER BY FriendlyName, DeviceIEEE`)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer rows.Close()
	type item struct {
		IEEE     string `json:"device_ieee"`
		Friendly string `json:"friendly_name"`
		LastSeen string `json:"last_seen_wib"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var x item
		var seen time.Time
		if err := rows.Scan(&x.IEEE, &x.Friendly, &seen); err != nil {
			dbFail(w, err)
			return
		}
		x.LastSeen = seen.Format("2006-01-02 15:04:05")
		items = append(items, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func validIEEE(s string) bool {
	if len(s) != 18 || !strings.HasPrefix(s, "0x") {
		return false
	}
	for _, c := range s[2:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (a *app) locAssign(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	var req struct {
		LineID       int      `json:"line_id"`
		SmvProcessID int64    `json:"smv_process_id"`
		NIK          string   `json:"nik"`
		DeviceIEEE   string   `json:"device_ieee"`
		TargetPerHou *float64 `json:"target_per_hour"`
		UpdatedBy    string   `json:"updated_by"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.NIK = strings.TrimSpace(req.NIK)
	req.DeviceIEEE = strings.ToLower(strings.TrimSpace(req.DeviceIEEE))
	req.UpdatedBy = strings.TrimSpace(req.UpdatedBy)
	if req.UpdatedBy == "" {
		req.UpdatedBy = "SPV"
	}
	if len(req.UpdatedBy) > 100 {
		req.UpdatedBy = req.UpdatedBy[:100]
	}
	if req.LineID <= 0 || req.SmvProcessID <= 0 {
		http.Error(w, "line_id dan smv_process_id wajib", http.StatusBadRequest)
		return
	}
	if req.NIK == "" && req.DeviceIEEE == "" {
		http.Error(w, "isi operator atau device", http.StatusBadRequest)
		return
	}
	if req.DeviceIEEE != "" && !validIEEE(req.DeviceIEEE) {
		http.Error(w, "device_ieee tidak valid (format 0x + 16 hex)", http.StatusBadRequest)
		return
	}
	if req.TargetPerHou != nil && (*req.TargetPerHou < 0 || *req.TargetPerHou > 100000) {
		http.Error(w, "target_per_hour di luar batas", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback()

	var wo, proses string
	var smvOPH sql.NullFloat64
	err = tx.QueryRowContext(ctx,
		`SELECT wo_no, nama_proses, output_per_h FROM dbo.gcc_smv_process WHERE id=@id`,
		sql.Named("id", req.SmvProcessID)).Scan(&wo, &proses, &smvOPH)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "proses tidak ditemukan di gcc_smv_process", http.StatusBadRequest)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}

	var one int
	err = tx.QueryRowContext(ctx,
		`SELECT 1 FROM dbo.Zigbee_Line WHERE LineID=@l AND Active=1`, sql.Named("l", req.LineID)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "line tidak ditemukan / nonaktif", http.StatusBadRequest)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}

	var nama sql.NullString
	if req.NIK != "" {
		err = tx.QueryRowContext(ctx,
			`SELECT TOP (1) LTRIM(RTRIM(name)) FROM dbo.employee WHERE LTRIM(RTRIM(nik))=@nik`,
			sql.Named("nik", req.NIK)).Scan(&nama)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "NIK tidak ditemukan di dbo.employee", http.StatusBadRequest)
			return
		}
		if err != nil {
			dbFail(w, err)
			return
		}
	}

	target := sql.NullFloat64{}
	if req.TargetPerHou != nil {
		target = sql.NullFloat64{Float64: *req.TargetPerHou, Valid: true}
	} else if smvOPH.Valid {
		target = smvOPH
	}

	// Tutup plotting aktif lama (proses yang sama di line ini, atau device yang sama) -> riwayat tetap tersimpan.
	if _, err = tx.ExecContext(ctx, `
UPDATE dbo.Zigbee_LineAssignment
   SET ValidToUtc=SYSUTCDATETIME()
 WHERE ValidToUtc IS NULL
   AND ((LineID=@l AND SmvProcessID=@p) OR (@dev<>'' AND DeviceIEEE=@dev))`,
		sql.Named("l", req.LineID), sql.Named("p", req.SmvProcessID), sql.Named("dev", req.DeviceIEEE)); err != nil {
		dbFail(w, err)
		return
	}

	if _, err = tx.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_LineAssignment
  (LineID, WoNo, SmvProcessID, NamaProses, NIK, Nama, DeviceIEEE, TargetPerHour, UpdatedBy)
VALUES (@l, @wo, @p, @proses, @nik, @nama, @dev, @tgt, @by)`,
		sql.Named("l", req.LineID), sql.Named("wo", wo), sql.Named("p", req.SmvProcessID),
		sql.Named("proses", proses), sql.Named("nik", nullStr(req.NIK)), sql.Named("nama", nama),
		sql.Named("dev", nullStr(req.DeviceIEEE)), sql.Named("tgt", target), sql.Named("by", req.UpdatedBy)); err != nil {
		dbFail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		dbFail(w, err)
		return
	}
	slog.Info("location assigned", "line_id", req.LineID, "process_id", req.SmvProcessID, "nik", req.NIK, "device", req.DeviceIEEE, "by", req.UpdatedBy)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) locUnassign(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	var req struct {
		LineID       int   `json:"line_id"`
		SmvProcessID int64 `json:"smv_process_id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.LineID <= 0 || req.SmvProcessID <= 0 {
		http.Error(w, "line_id dan smv_process_id wajib", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	res, err := a.db.ExecContext(ctx, `
UPDATE dbo.Zigbee_LineAssignment SET ValidToUtc=SYSUTCDATETIME()
 WHERE ValidToUtc IS NULL AND LineID=@l AND SmvProcessID=@p`,
		sql.Named("l", req.LineID), sql.Named("p", req.SmvProcessID))
	if err != nil {
		dbFail(w, err)
		return
	}
	n, _ := res.RowsAffected()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "closed": n})
}
