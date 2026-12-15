package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func lineIDFromPath(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		http.Error(w, "id line tidak valid", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func cleanUpdatedBy(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "SPV"
	}
	if len(s) > 100 {
		s = s[:100]
	}
	return s
}

// GET /api/location/lines/{id}/operators : operator aktif di satu line beserta proses yang dipegang.
func (a *app) locOperators(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, ok := lineIDFromPath(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	rows, err := a.db.QueryContext(ctx, `
SELECT o.NIK, COALESCE(o.Nama,''), DATEADD(HOUR,7,o.ValidFromUtc), COALESCE(o.UpdatedBy,''),
       p.SmvProcessID, p.NamaProses, p.TargetPerHour,
       COALESCE(NULLIF(LTRIM(RTRIM(p.MachineType)),''), LTRIM(RTRIM(sp.mesin)), ''),
       COALESCE(LTRIM(RTRIM(p.MachineID)), ''),
       COALESCE(LTRIM(RTRIM(p.MachineProcessID)), ''),
       COALESCE(LTRIM(RTRIM(p.WoNo)), ''),
       COALESCE(p.GccLineID, 0),
       COALESCE(p.CodeSession,''),
       COALESCE(LTRIM(RTRIM(e.rfid_no)),'')
  FROM dbo.Zigbee_LineOperator o
  LEFT JOIN dbo.Zigbee_OperatorProcess p
    ON p.NIK=o.NIK AND p.LineID=o.LineID AND p.ValidToUtc IS NULL
  LEFT JOIN dbo.gcc_smv_process sp ON sp.id=p.SmvProcessID
  LEFT JOIN dbo.employee e ON LTRIM(RTRIM(e.nik))=LTRIM(RTRIM(o.NIK))
 WHERE o.LineID=@l AND o.ValidToUtc IS NULL
 ORDER BY o.Nama, o.NIK, p.ValidFromUtc, p.ID`, sql.Named("l", lineID))
	if err != nil {
		dbFail(w, err)
		return
	}
	defer rows.Close()
	type procItem struct {
		ProcessID        int64    `json:"smv_process_id"`
		ProcessName      string   `json:"nama_proses"`
		TargetPerHou     *float64 `json:"target_per_hour"`
		Machine          string   `json:"mesin"`
		MachineID        string   `json:"machine_id,omitempty"`
		MachineProcessID string   `json:"machine_process_id,omitempty"`
		WoNo             string   `json:"wo_no,omitempty"`
		GccLineID        int64    `json:"gcc_line_id,omitempty"`
		CodeSession      string   `json:"code_session,omitempty"`
	}
	type item struct {
		NIK              string     `json:"nik"`
		Name             string     `json:"nama"`
		RFIDNo           string     `json:"rfid_no"`
		Since            string     `json:"since_wib"`
		UpdatedBy        string     `json:"updated_by"`
		ProcessID        int64      `json:"smv_process_id"`
		ProcessName      string     `json:"nama_proses"`
		TargetPerHou     *float64   `json:"target_per_hour"`
		Machine          string     `json:"mesin"`
		MachineID        string     `json:"machine_id,omitempty"`
		MachineProcessID string     `json:"machine_process_id,omitempty"`
		WoNo             string     `json:"wo_no,omitempty"`
		GccLineID        int64      `json:"gcc_line_id,omitempty"`
		Processes        []procItem `json:"processes"`
	}
	items := make([]item, 0)
	byNIK := map[string]int{}
	for rows.Next() {
		var nik, name, updatedBy, machine, machineID, machineProcID, woNo, codeSess, rfidNo string
		var since time.Time
		var pid sql.NullInt64
		var pname sql.NullString
		var tgt sql.NullFloat64
		var gccLineID int64
		if err := rows.Scan(&nik, &name, &since, &updatedBy, &pid, &pname, &tgt, &machine, &machineID, &machineProcID, &woNo, &gccLineID, &codeSess, &rfidNo); err != nil {
			dbFail(w, err)
			return
		}
		idx, ok := byNIK[nik]
		if !ok {
			idx = len(items)
			byNIK[nik] = idx
			items = append(items, item{
				NIK:       nik,
				Name:      name,
				RFIDNo:    rfidNo,
				Since:     since.Format("2006-01-02 15:04"),
				UpdatedBy: updatedBy,
				Processes: make([]procItem, 0),
			})
		}
		if pid.Valid && pid.Int64 > 0 {
			p := procItem{
				ProcessID:        pid.Int64,
				ProcessName:      pname.String,
				Machine:          machine,
				MachineID:        machineID,
				MachineProcessID: machineProcID,
				WoNo:             woNo,
				GccLineID:        gccLineID,
				CodeSession:      codeSess,
			}
			if tgt.Valid {
				v := tgt.Float64
				p.TargetPerHou = &v
			}
			items[idx].Processes = append(items[idx].Processes, p)
			if items[idx].ProcessID == 0 {
				items[idx].ProcessID = p.ProcessID
				items[idx].ProcessName = p.ProcessName
				items[idx].TargetPerHou = p.TargetPerHou
				items[idx].Machine = p.Machine
				items[idx].MachineID = p.MachineID
				items[idx].MachineProcessID = p.MachineProcessID
				items[idx].WoNo = p.WoNo
				items[idx].GccLineID = p.GccLineID
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"line_id": lineID, "items": items})
}

// POST /api/location/lines/{id}/operators : tambah operator ke line.
// Jika operator masih aktif di line lain, otomatis dipindah (riwayat lama ditutup,
// proses lama ikut ditutup karena milik WO line lama).
func (a *app) locOperatorAdd(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, ok := lineIDFromPath(w, r)
	if !ok {
		return
	}
	var req struct {
		NIK       string `json:"nik"`
		UpdatedBy string `json:"updated_by"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	nik := strings.TrimSpace(req.NIK)
	by := cleanUpdatedBy(req.UpdatedBy)
	if nik == "" || len(nik) > 64 {
		http.Error(w, "NIK wajib diisi", http.StatusBadRequest)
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

	var lineName string
	err = tx.QueryRowContext(ctx,
		`SELECT LineName FROM dbo.Zigbee_Line WHERE LineID=@l AND Active=1`, sql.Named("l", lineID)).Scan(&lineName)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "line tidak ditemukan / nonaktif", http.StatusBadRequest)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}

	var nama sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT TOP (1) LTRIM(RTRIM(name)) FROM dbo.employee WHERE LTRIM(RTRIM(nik))=@nik`,
		sql.Named("nik", nik)).Scan(&nama)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "NIK tidak ditemukan di dbo.employee", http.StatusBadRequest)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}

	movedFrom := ""
	var curLine int
	var curLineName string
	err = tx.QueryRowContext(ctx, `
SELECT TOP (1) o.LineID, l.LineName
  FROM dbo.Zigbee_LineOperator o
  JOIN dbo.Zigbee_Line l ON l.LineID=o.LineID
 WHERE o.NIK=@nik AND o.ValidToUtc IS NULL`, sql.Named("nik", nik)).Scan(&curLine, &curLineName)
	switch {
	case err == nil:
		if curLine == lineID {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "already": true, "nama": nama.String})
			return
		}
		movedFrom = curLineName
		if _, err = tx.ExecContext(ctx,
			`UPDATE dbo.Zigbee_LineOperator SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND ValidToUtc IS NULL`,
			sql.Named("nik", nik)); err != nil {
			dbFail(w, err)
			return
		}
		if _, err = tx.ExecContext(ctx,
			`UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND ValidToUtc IS NULL`,
			sql.Named("nik", nik)); err != nil {
			dbFail(w, err)
			return
		}
	case errors.Is(err, sql.ErrNoRows):
		// belum aktif di line mana pun
	default:
		dbFail(w, err)
		return
	}

	if _, err = tx.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_LineOperator (LineID, NIK, Nama, UpdatedBy) VALUES (@l, @nik, @nama, @by)`,
		sql.Named("l", lineID), sql.Named("nik", nik), sql.Named("nama", nama), sql.Named("by", by)); err != nil {
		dbFail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		dbFail(w, err)
		return
	}
	slog.Info("line operator added", "line", lineName, "nik", nik, "moved_from", movedFrom, "by", by)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "nama": nama.String, "line": lineName, "moved_from": movedFrom,
	})
}

// POST /api/location/lines/{id}/operators/remove : lepas operator dari line (riwayat tetap ada).
func (a *app) locOperatorRemove(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, ok := lineIDFromPath(w, r)
	if !ok {
		return
	}
	var req struct {
		NIK string `json:"nik"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	nik := strings.TrimSpace(req.NIK)
	if nik == "" {
		http.Error(w, "NIK wajib diisi", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
UPDATE dbo.Zigbee_LineOperator SET ValidToUtc=SYSUTCDATETIME()
 WHERE LineID=@l AND NIK=@nik AND ValidToUtc IS NULL`,
		sql.Named("l", lineID), sql.Named("nik", nik))
	if err != nil {
		dbFail(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if _, err = tx.ExecContext(ctx, `
UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME()
 WHERE LineID=@l AND NIK=@nik AND ValidToUtc IS NULL`,
		sql.Named("l", lineID), sql.Named("nik", nik)); err != nil {
		dbFail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		dbFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "closed": n})
}
