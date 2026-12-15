package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// GET /api/location/lines/{id}/wo : WO yang sedang jalan di line (atau wo = null).
func (a *app) locLineWO(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, ok := lineIDFromPath(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var wo, style, buyer, item string
	var since time.Time
	err := a.db.QueryRowContext(ctx, `
SELECT TOP (1) WoNo, COALESCE(Style,''), COALESCE(Buyer,''), COALESCE(Item,''), DATEADD(HOUR,7,ValidFromUtc)
  FROM dbo.Zigbee_LineWO
 WHERE LineID=@l AND ValidToUtc IS NULL`, sql.Named("l", lineID)).Scan(&wo, &style, &buyer, &item, &since)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusOK, map[string]any{"line_id": lineID, "wo": nil})
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"line_id": lineID,
		"wo": map[string]any{
			"wo_no": wo, "style": style, "buyer": buyer, "item": item,
			"since_wib": since.Format("2006-01-02 15:04"),
		},
	})
}

// POST /api/location/lines/{id}/wo : set WO yang jalan di line.
// Mengganti WO menutup WO lama dan semua proses operator di line itu (proses milik WO lama).
func (a *app) locLineWOSet(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, ok := lineIDFromPath(w, r)
	if !ok {
		return
	}
	var req struct {
		WoNo      string `json:"wo_no"`
		UpdatedBy string `json:"updated_by"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	wo := strings.TrimSpace(req.WoNo)
	by := cleanUpdatedBy(req.UpdatedBy)
	if wo == "" || len(wo) > 50 {
		http.Error(w, "wo_no wajib diisi", http.StatusBadRequest)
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

	var one int
	err = tx.QueryRowContext(ctx,
		`SELECT 1 FROM dbo.Zigbee_Line WHERE LineID=@l AND Active=1`, sql.Named("l", lineID)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "line tidak ditemukan / nonaktif", http.StatusBadRequest)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}

	var cnt int64
	var style, buyer, item sql.NullString
	err = tx.QueryRowContext(ctx, `
SELECT COUNT_BIG(1), MAX(style), MAX(buyer), MAX(item)
  FROM dbo.gcc_smv_process WHERE wo_no=@wo`, sql.Named("wo", wo)).Scan(&cnt, &style, &buyer, &item)
	if err != nil {
		dbFail(w, err)
		return
	}
	if cnt == 0 {
		http.Error(w, "WO tidak ditemukan di gcc_smv_process", http.StatusBadRequest)
		return
	}

	var current string
	err = tx.QueryRowContext(ctx,
		`SELECT TOP (1) WoNo FROM dbo.Zigbee_LineWO WHERE LineID=@l AND ValidToUtc IS NULL`,
		sql.Named("l", lineID)).Scan(&current)
	if err == nil && current == wo {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "already": true, "cleared_processes": 0})
		return
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		dbFail(w, err)
		return
	}

	if _, err = tx.ExecContext(ctx,
		`UPDATE dbo.Zigbee_LineWO SET ValidToUtc=SYSUTCDATETIME() WHERE LineID=@l AND ValidToUtc IS NULL`,
		sql.Named("l", lineID)); err != nil {
		dbFail(w, err)
		return
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE LineID=@l AND ValidToUtc IS NULL`,
		sql.Named("l", lineID))
	if err != nil {
		dbFail(w, err)
		return
	}
	cleared, _ := res.RowsAffected()

	if _, err = tx.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_LineWO (LineID, WoNo, Style, Buyer, Item, UpdatedBy)
VALUES (@l, @wo, @style, @buyer, @item, @by)`,
		sql.Named("l", lineID), sql.Named("wo", wo), sql.Named("style", style),
		sql.Named("buyer", buyer), sql.Named("item", item), sql.Named("by", by)); err != nil {
		dbFail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		dbFail(w, err)
		return
	}
	slog.Info("line WO set", "line_id", lineID, "wo", wo, "previous", current, "cleared_processes", cleared, "by", by)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared_processes": cleared})
}

// GET /api/location/lines/{id}/processes : proses milik WO yang sedang jalan di line.
func (a *app) locLineProcesses(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, ok := lineIDFromPath(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	rows, err := a.db.QueryContext(ctx, `
SELECT p.id, p.nama_proses, COALESCE(p.mesin,''), p.smv_minute, p.output_per_h
  FROM dbo.gcc_smv_process p
 WHERE p.wo_no = (SELECT TOP (1) WoNo FROM dbo.Zigbee_LineWO WHERE LineID=@l AND ValidToUtc IS NULL)
 ORDER BY p.id`, sql.Named("l", lineID))
	if err != nil {
		dbFail(w, err)
		return
	}
	defer rows.Close()
	type item struct {
		ID         int64    `json:"id"`
		Process    string   `json:"nama_proses"`
		Machine    string   `json:"mesin"`
		SMV        *float64 `json:"smv_minute"`
		OutputPerH *float64 `json:"output_per_h"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var x item
		var smv, oph sql.NullFloat64
		if err := rows.Scan(&x.ID, &x.Process, &x.Machine, &smv, &oph); err != nil {
			dbFail(w, err)
			return
		}
		if smv.Valid {
			x.SMV = &smv.Float64
		}
		if oph.Valid {
			x.OutputPerH = &oph.Float64
		}
		items = append(items, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"line_id": lineID, "items": items})
}

// POST /api/location/lines/{id}/operators/process : tambah / ganti / hapus proses operator.
// action: "add" (tambah proses baru), "replace" (ganti replace_process_id -> smv_process_id),
// "remove" (hapus 1 proses: smv_process_id / replace_process_id).
func (a *app) locOperatorProcess(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, ok := lineIDFromPath(w, r)
	if !ok {
		return
	}
	var req struct {
		NIK              string `json:"nik"`
		SmvProcessID     int64  `json:"smv_process_id"`
		ReplaceProcessID int64  `json:"replace_process_id"`
		Action           string `json:"action"`
		UpdatedBy        string `json:"updated_by"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	nik := strings.TrimSpace(req.NIK)
	by := cleanUpdatedBy(req.UpdatedBy)
	if nik == "" {
		http.Error(w, "NIK wajib diisi", http.StatusBadRequest)
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		if req.SmvProcessID <= 0 {
			action = "remove"
		} else if req.ReplaceProcessID > 0 {
			action = "replace"
		} else {
			action = "add"
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback()

	var one int
	err = tx.QueryRowContext(ctx, `
SELECT 1 FROM dbo.Zigbee_LineOperator WHERE LineID=@l AND NIK=@nik AND ValidToUtc IS NULL`,
		sql.Named("l", lineID), sql.Named("nik", nik)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "operator tidak ada di line ini", http.StatusBadRequest)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}

	if action == "remove" {
		targetID := req.ReplaceProcessID
		if targetID <= 0 {
			targetID = req.SmvProcessID
		}
		if targetID > 0 {
			_, err = tx.ExecContext(ctx,
				`UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND SmvProcessID=@pid AND ValidToUtc IS NULL`,
				sql.Named("nik", nik), sql.Named("pid", targetID))
		} else {
			_, err = tx.ExecContext(ctx,
				`UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND ValidToUtc IS NULL`,
				sql.Named("nik", nik))
		}
		if err != nil {
			dbFail(w, err)
			return
		}
		if err = tx.Commit(); err != nil {
			dbFail(w, err)
			return
		}
		slog.Info("operator process removed", "line_id", lineID, "nik", nik, "process_id", targetID, "by", by)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": true})
		return
	}

	if req.SmvProcessID <= 0 {
		http.Error(w, "proses wajib dipilih", http.StatusBadRequest)
		return
	}

	var activeWO, procWO, procName string
	var oph sql.NullFloat64
	err = tx.QueryRowContext(ctx,
		`SELECT TOP (1) WoNo FROM dbo.Zigbee_LineWO WHERE LineID=@l AND ValidToUtc IS NULL`,
		sql.Named("l", lineID)).Scan(&activeWO)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "line belum punya WO, pilih WO dulu", http.StatusBadRequest)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	err = tx.QueryRowContext(ctx,
		`SELECT wo_no, nama_proses, output_per_h FROM dbo.gcc_smv_process WHERE id=@id`,
		sql.Named("id", req.SmvProcessID)).Scan(&procWO, &procName, &oph)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "proses tidak ditemukan di gcc_smv_process", http.StatusBadRequest)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	if procWO != activeWO {
		http.Error(w, "proses bukan milik WO yang sedang jalan di line ini", http.StatusBadRequest)
		return
	}

	if action == "replace" && req.ReplaceProcessID > 0 {
		if req.ReplaceProcessID == req.SmvProcessID {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "already": true})
			return
		}
		if _, err = tx.ExecContext(ctx,
			`UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND SmvProcessID=@pid AND ValidToUtc IS NULL`,
			sql.Named("nik", nik), sql.Named("pid", req.ReplaceProcessID)); err != nil {
			dbFail(w, err)
			return
		}
	}

	var exists int
	err = tx.QueryRowContext(ctx,
		`SELECT 1 FROM dbo.Zigbee_OperatorProcess WHERE NIK=@nik AND SmvProcessID=@pid AND ValidToUtc IS NULL`,
		sql.Named("nik", nik), sql.Named("pid", req.SmvProcessID)).Scan(&exists)
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "already": true})
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		dbFail(w, err)
		return
	}

	if _, err = tx.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_OperatorProcess (LineID, NIK, WoNo, SmvProcessID, NamaProses, TargetPerHour, UpdatedBy)
VALUES (@l, @nik, @wo, @pid, @proses, @tgt, @by)`,
		sql.Named("l", lineID), sql.Named("nik", nik), sql.Named("wo", activeWO),
		sql.Named("pid", req.SmvProcessID), sql.Named("proses", procName),
		sql.Named("tgt", oph), sql.Named("by", by)); err != nil {
		if strings.Contains(err.Error(), "UX_Zigbee_OperatorProcess_ActiveNik") {
			http.Error(w, "jalankan sql/11_multi_process.sql di SSMS untuk mengaktifkan multi-proses", http.StatusConflict)
			return
		}
		dbFail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		dbFail(w, err)
		return
	}
	slog.Info("operator process saved", "action", action, "line_id", lineID, "nik", nik, "process_id", req.SmvProcessID, "by", by)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
