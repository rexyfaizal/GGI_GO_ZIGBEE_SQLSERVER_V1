package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// GET /api/location/gcc/lines?sub=MJ1 -> daftar line dari API GCC untuk dropdown mapping.
func (a *app) locGccLines(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	sub := strings.TrimSpace(r.URL.Query().Get("sub"))
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	items, err := a.fetchGccLines(ctx, sub)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GET /api/location/lines/{id}/gcc -> ambil mapping GCC aktif untuk line dashboard.
func (a *app) locLineGccGet(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || lineID <= 0 {
		http.Error(w, "line_id tidak valid", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var gccLineID int
	var branch, label string
	var updatedAt time.Time
	err = a.db.QueryRowContext(ctx, `
SELECT GccLineID, COALESCE(GccBranch,''), COALESCE(GccLineLabel,''), DATEADD(HOUR,7,UpdatedAtUtc)
  FROM dbo.Zigbee_LineGccMap
 WHERE LineID=@l`, sql.Named("l", lineID)).Scan(&gccLineID, &branch, &label, &updatedAt)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusOK, map[string]any{"mapped": false})
		return
	}
	if err != nil {
		if strings.Contains(err.Error(), "Invalid object name") {
			writeJSON(w, http.StatusOK, map[string]any{"mapped": false, "need_migration": true})
			return
		}
		http.Error(w, "gagal baca mapping GCC", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mapped":         true,
		"gcc_line_id":    gccLineID,
		"gcc_branch":     branch,
		"gcc_line_label": label,
		"updated_at_wib": updatedAt.Format("2006-01-02 15:04"),
	})
}

// POST /api/location/lines/{id}/gcc -> simpan mapping Line Dashboard <-> Line API GCC.
func (a *app) locLineGccSet(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || lineID <= 0 {
		http.Error(w, "line_id tidak valid", http.StatusBadRequest)
		return
	}
	var req struct {
		GccLineID    int    `json:"gcc_line_id"`
		GccBranch    string `json:"gcc_branch"`
		GccLineLabel string `json:"gcc_line_label"`
		UpdatedBy    string `json:"updated_by"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.GccLineID <= 0 {
		http.Error(w, "gcc_line_id wajib diisi", http.StatusBadRequest)
		return
	}
	by := defaultString(strings.TrimSpace(req.UpdatedBy), "SPV")
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	_, err = a.db.ExecContext(ctx, `
MERGE dbo.Zigbee_LineGccMap AS t
USING (SELECT @l AS LineID) AS s ON t.LineID = s.LineID
WHEN MATCHED THEN
  UPDATE SET GccLineID=@gid, GccBranch=@br, GccLineLabel=@lbl, UpdatedAtUtc=SYSUTCDATETIME(), UpdatedBy=@by
WHEN NOT MATCHED THEN
  INSERT (LineID, GccLineID, GccBranch, GccLineLabel, UpdatedBy)
  VALUES (@l, @gid, @br, @lbl, @by);`,
		sql.Named("l", lineID),
		sql.Named("gid", req.GccLineID),
		sql.Named("br", strings.TrimSpace(req.GccBranch)),
		sql.Named("lbl", strings.TrimSpace(req.GccLineLabel)),
		sql.Named("by", by))
	if err != nil {
		if strings.Contains(err.Error(), "Invalid object name") {
			http.Error(w, "tabel Zigbee_LineGccMap belum ada: jalankan sql/13_gcc_api.sql di SSMS", http.StatusServiceUnavailable)
			return
		}
		slog.Error("simpan mapping GCC gagal", "error", err)
		http.Error(w, "gagal simpan mapping GCC", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gcc_line_id": req.GccLineID})
}

type gccDetected struct {
	WoNo        string
	CodeSession string
	Style       string
	BuyerName   string
}

// detectGccSession mencari WO aktif di GCC untuk line pada tanggal workDate (load-data),
// lalu mencocokkan tiap WO ke sesi yang aktif. Harus tepat 1 WO yang punya sesi aktif.
// Error status: 404 (tidak ada sesi), 409 (lebih dari 1 sesi), 502 (gagal panggil GCC).
func (a *app) detectGccSession(ctx context.Context, gccLineID int, workDate string) (gccDetected, int, error) {
	load, err := a.fetchGccLoadData(ctx, []int{gccLineID}, workDate, workDate)
	if err != nil {
		return gccDetected{}, http.StatusBadGateway, err
	}
	var candidates []gccLoadWO
	for _, ln := range load.Lines {
		if ln.LineID != gccLineID {
			continue
		}
		for _, wo := range ln.WorkOrders {
			if strings.TrimSpace(wo.WoNo) == "" || wo.StartDate > workDate || wo.FinishDate < workDate {
				continue
			}
			candidates = append(candidates, wo)
		}
	}
	if len(candidates) == 0 {
		return gccDetected{}, http.StatusNotFound, fmt.Errorf("tidak ada WO aktif di GCC untuk line_id %d pada %s", gccLineID, workDate)
	}

	// Cek sesi tiap kandidat secara paralel.
	var mu sync.Mutex
	var wg sync.WaitGroup
	hits := make([]gccDetected, 0)
	var firstErr error
	for _, wo := range candidates {
		wg.Add(1)
		go func(wo gccLoadWO) {
			defer wg.Done()
			woNo := strings.TrimSpace(wo.WoNo)
			sessions, err := a.fetchGccSessions(ctx, woNo, gccLineID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			for _, s := range sessions {
				if strings.EqualFold(s.Status, "active") && strings.TrimSpace(s.CodeSession) != "" {
					hits = append(hits, gccDetected{
						WoNo:        woNo,
						CodeSession: strings.TrimSpace(s.CodeSession),
						Style:       wo.Style,
						BuyerName:   wo.BuyerName,
					})
					return
				}
			}
		}(wo)
	}
	wg.Wait()

	switch {
	case len(hits) == 1:
		return hits[0], http.StatusOK, nil
	case len(hits) > 1:
		list := make([]string, 0, len(hits))
		for _, h := range hits {
			list = append(list, h.WoNo)
		}
		return gccDetected{}, http.StatusConflict, fmt.Errorf("lebih dari 1 WO punya sesi aktif di line ini (%s). Tutup salah satu sesi di GCC", strings.Join(list, ", "))
	case firstErr != nil:
		return gccDetected{}, http.StatusBadGateway, firstErr
	default:
		return gccDetected{}, http.StatusNotFound, fmt.Errorf("belum ada sesi aktif di GCC untuk line_id %d pada %s. Mulai sesi di GCC dengan WO yang sedang dikerjakan", gccLineID, workDate)
	}
}

// GET /api/location/lines/{id}/gcc/wos -> daftar WO aktif hari ini dari API GCC (load-data) untuk line ini.
func (a *app) locLineGccWOs(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || lineID <= 0 {
		http.Error(w, "line_id tidak valid", http.StatusBadRequest)
		return
	}
	workDate, err := parseDate(strings.TrimSpace(r.URL.Query().Get("work_date")))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	var gccLineID int
	err = a.db.QueryRowContext(ctx, `SELECT GccLineID FROM dbo.Zigbee_LineGccMap WHERE LineID=@l`, sql.Named("l", lineID)).Scan(&gccLineID)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusOK, map[string]any{"line_id": lineID, "mapped": false, "items": []any{}})
		return
	}
	if err != nil {
		http.Error(w, "gagal baca mapping GCC", http.StatusInternalServerError)
		return
	}

	load, err := a.fetchGccLoadData(ctx, []int{gccLineID}, workDate, workDate)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	items := make([]gccLoadWO, 0)
	seen := map[string]bool{}
	for _, ln := range load.Lines {
		if ln.LineID != gccLineID {
			continue
		}
		for _, wo := range ln.WorkOrders {
			wono := strings.TrimSpace(wo.WoNo)
			if wono == "" || seen[wono] || wo.StartDate > workDate || wo.FinishDate < workDate {
				continue
			}
			seen[wono] = true
			wo.WoNo = wono
			items = append(items, wo)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"line_id":     lineID,
		"gcc_line_id": gccLineID,
		"work_date":   workDate,
		"mapped":      true,
		"items":       items,
	})
}

// POST /api/location/lines/{id}/gcc/sync -> tarik operator, proses, mesin, style, dan target dari API GCC ke DB lokal.
func (a *app) locLineGccSync(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || lineID <= 0 {
		http.Error(w, "line_id tidak valid", http.StatusBadRequest)
		return
	}
	// wo_no dikirim dari dropdown WO GCC yang dipilih SPV; jika kosong, fallback deteksi otomatis.
	var req struct {
		WoNo       string `json:"wo_no"`
		WorkDate   string `json:"work_date"`
		OutputHour int    `json:"output_hour"`
		UpdatedBy  string `json:"updated_by"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "body JSON tidak valid", http.StatusBadRequest)
		return
	}
	workDate, err := parseDate(strings.TrimSpace(req.WorkDate))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	by := defaultString(strings.TrimSpace(req.UpdatedBy), "gcc-sync")

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	// 1. Ambil mapping GccLineID untuk line ini.
	var gccLineID int
	var gccLineLabel string
	err = a.db.QueryRowContext(ctx, `SELECT GccLineID, COALESCE(GccLineLabel,'') FROM dbo.Zigbee_LineGccMap WHERE LineID=@l`, sql.Named("l", lineID)).Scan(&gccLineID, &gccLineLabel)
	if err == sql.ErrNoRows {
		http.Error(w, "line ini belum di-mapping ke Line GCC. Simpan mapping dulu.", http.StatusBadRequest)
		return
	}
	if err != nil {
		if strings.Contains(err.Error(), "Invalid object name") {
			http.Error(w, "tabel Zigbee_LineGccMap belum ada: jalankan sql/13_gcc_api.sql di SSMS", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "gagal baca mapping GCC", http.StatusInternalServerError)
		return
	}

	// 2. Step 1: cari code_session berdasarkan WO yang dipilih SPV (atau auto-detect jika WO kosong).
	woNo := strings.TrimSpace(req.WoNo)
	var codeSession string
	if woNo != "" {
		sessions, err := a.fetchGccSessions(ctx, woNo, gccLineID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if len(sessions) == 0 {
			lbl := defaultString(strings.TrimSpace(gccLineLabel), fmt.Sprintf("Line %d", gccLineID))
			http.Error(w, fmt.Sprintf("code_session tidak ditemukan di GCC untuk WO %s di %s (ID %d). Pastikan sesi realtime sudah dimulai di menu GCC dengan memilih WO tersebut.", woNo, lbl, gccLineID), http.StatusNotFound)
			return
		}
		codeSession = sessions[0].CodeSession
		for _, s := range sessions {
			if strings.EqualFold(s.Status, "active") {
				codeSession = s.CodeSession
				break
			}
		}
	} else {
		det, status, err := a.detectGccSession(ctx, gccLineID, workDate)
		if err != nil {
			http.Error(w, err.Error(), status)
			return
		}
		woNo = det.WoNo
		codeSession = det.CodeSession
	}

	// 3. Step 2: tarik semua target untuk code_session.
	tResp, err := a.fetchGccTargets(ctx, codeSession, req.OutputHour)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// Shift dari GCC (sesi). Default 1 jika GCC tidak mengembalikan shift_no.
	shiftNo := tResp.ShiftNo
	if shiftNo <= 0 {
		shiftNo = 1
	}

	// 4. Filter hanya line yang cocok dengan gccLineID, process_assignment_type == "assigned", dan dedupe per (NIK, ProcessID).
	type syncItem struct {
		NIK                  string
		OperatorName         string
		ProcessID            int64
		ProcessName          string
		MachineType          string
		MachineID            string
		MachineProcessID     string
		WoNo                 string
		Style                string
		CapacityPerHour      float64
		TargetThisPeriod     int
		TargetUntilPeriodEnd int
		TargetPerDay         int
		TargetPerShift       int
	}
	dedupe := map[string]syncItem{}
	order := make([]string, 0)
	primaryWO := woNo
	primaryStyle := ""
	primaryBuyer := ""

	for _, wo := range tResp.WorkOrder {
		// Hanya WO yang dipilih di sesi (session_wo) pada line ini. WO lain di line yang sama diabaikan.
		if wo.LineID != gccLineID || !wo.SessionWO {
			continue
		}
		if woNo != "" && !strings.EqualFold(strings.TrimSpace(wo.WorkOrderNo), woNo) {
			continue
		}
		if wo.WorkOrderNo != "" {
			primaryWO = wo.WorkOrderNo
		}
		if wo.Style != "" {
			primaryStyle = wo.Style
		}
		if wo.BuyerName != "" {
			primaryBuyer = wo.BuyerName
		}
		if wo.SmvTarget == nil {
			continue
		}
		for _, t := range wo.SmvTarget.Targets {
			if t.LineID != gccLineID {
				continue
			}
			if !strings.EqualFold(t.ProcessAssignmentType, "assigned") {
				continue
			}
			nik := strings.TrimSpace(t.EmployeeID)
			if nik == "" || t.ProcessID <= 0 {
				continue
			}
			key := fmt.Sprintf("%s|%d", nik, t.ProcessID)
			if _, exists := dedupe[key]; exists {
				continue
			}
			dedupe[key] = syncItem{
				NIK:                  nik,
				OperatorName:         strings.TrimSpace(t.EmployeeName),
				ProcessID:            t.ProcessID,
				ProcessName:          strings.TrimSpace(t.ProcessName),
				MachineType:          strings.TrimSpace(t.MachineType),
				MachineID:            strings.TrimSpace(t.MachineID),
				MachineProcessID:     strings.TrimSpace(t.MachineProcessID),
				WoNo:                 defaultString(wo.WorkOrderNo, primaryWO),
				Style:                defaultString(wo.Style, primaryStyle),
				CapacityPerHour:      t.CapacityPcsPerHour,
				TargetThisPeriod:     t.TargetThisPeriod,
				TargetUntilPeriodEnd: t.TargetUntilPeriodEnd,
				TargetPerShift:       t.TargetPerShift,
				TargetPerDay:         wo.SmvTarget.TargetPerDay,
			}
			order = append(order, key)
		}
	}

	if len(order) == 0 {
		http.Error(w, fmt.Sprintf("sesi %s ditemukan, tapi tidak ada target assigned untuk line_id %d", codeSession, gccLineID), http.StatusNotFound)
		return
	}

	// 5. Simpan ke DB dalam 1 transaksi: LineWO, LineOperator, OperatorProcess, dan SmvTargetSnapshot.
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		http.Error(w, "gagal mulai transaksi DB", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	if primaryWO != "" {
		_, _ = tx.ExecContext(ctx, `UPDATE dbo.Zigbee_LineWO SET ValidToUtc=SYSUTCDATETIME() WHERE LineID=@l AND ValidToUtc IS NULL`, sql.Named("l", lineID))
		_, err = tx.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_LineWO (LineID, WoNo, Style, Buyer, Item, UpdatedBy)
VALUES (@l, @wo, @st, @byr, '', @by)`,
			sql.Named("l", lineID), sql.Named("wo", primaryWO), sql.Named("st", primaryStyle), sql.Named("byr", primaryBuyer), sql.Named("by", by))
		if err != nil {
			slog.Error("sync GCC insert LineWO gagal", "error", err)
			http.Error(w, "gagal simpan WO line", http.StatusInternalServerError)
			return
		}
	}

	// Tutup penempatan operator & proses lama di line ini agar diganti bersih dengan sesi GCC terbaru.
	_, _ = tx.ExecContext(ctx, `UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE LineID=@l AND ValidToUtc IS NULL`, sql.Named("l", lineID))
	_, _ = tx.ExecContext(ctx, `UPDATE dbo.Zigbee_LineOperator SET ValidToUtc=SYSUTCDATETIME() WHERE LineID=@l AND ValidToUtc IS NULL`, sql.Named("l", lineID))

	// Hapus snapshot lama untuk kombinasi (WorkDate, LineID, ShiftNo, OutputHour) yang sama agar tidak dobel.
	_, _ = tx.ExecContext(ctx, `
DELETE FROM dbo.Zigbee_SmvTargetSnapshot
 WHERE WorkDate=@wd AND LineID=@l AND ShiftNo=@sh AND COALESCE(OutputHour,0)=@hr`,
		sql.Named("wd", workDate), sql.Named("l", lineID), sql.Named("sh", shiftNo), sql.Named("hr", req.OutputHour))

	seenOp := map[string]bool{}
	for _, key := range order {
		it := dedupe[key]

		// Pastikan operator masuk LineOperator (sekali per NIK).
		if !seenOp[it.NIK] {
			seenOp[it.NIK] = true
			// Jika operator masih aktif di line lain, tutup dulu agar unique index tetap aman.
			_, _ = tx.ExecContext(ctx, `UPDATE dbo.Zigbee_LineOperator SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND ValidToUtc IS NULL`, sql.Named("nik", it.NIK))
			_, err = tx.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_LineOperator (LineID, NIK, Nama, UpdatedBy)
VALUES (@l, @nik, @nama, @by)`,
				sql.Named("l", lineID), sql.Named("nik", it.NIK), sql.Named("nama", it.OperatorName), sql.Named("by", by))
			if err != nil {
				slog.Error("sync GCC insert LineOperator gagal", "nik", it.NIK, "error", err)
				http.Error(w, "gagal simpan operator: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}

		// Tutup proses yang sama bila masih aktif di line lain (unique index NIK + SmvProcessID).
		_, _ = tx.ExecContext(ctx, `UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND SmvProcessID=@pid AND ValidToUtc IS NULL`,
			sql.Named("nik", it.NIK), sql.Named("pid", it.ProcessID))

		_, err = tx.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_OperatorProcess
  (LineID, NIK, WoNo, SmvProcessID, NamaProses, TargetPerHour, GccLineID, MachineType, MachineID, MachineProcessID, CodeSession, UpdatedBy)
VALUES
  (@l, @nik, @wo, @pid, @pname, @tph, @gid, @mt, NULLIF(@mid,''), NULLIF(@mpid,''), @cs, @by)`,
			sql.Named("l", lineID), sql.Named("nik", it.NIK), sql.Named("wo", it.WoNo),
			sql.Named("pid", it.ProcessID), sql.Named("pname", it.ProcessName), sql.Named("tph", it.CapacityPerHour),
			sql.Named("gid", gccLineID), sql.Named("mt", it.MachineType),
			sql.Named("mid", it.MachineID), sql.Named("mpid", it.MachineProcessID),
			sql.Named("cs", codeSession), sql.Named("by", by))
		if err != nil {
			slog.Error("sync GCC insert OperatorProcess gagal", "nik", it.NIK, "pid", it.ProcessID, "error", err)
			http.Error(w, "gagal simpan proses (pastikan sql/13_gcc_api.sql + sql/15_machine_id_gcc.sql sudah dijalankan): "+err.Error(), http.StatusInternalServerError)
			return
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_SmvTargetSnapshot
  (LineID, GccLineID, CodeSession, WorkDate, ShiftNo, OutputHour, WoNo, Style, NIK, OperatorName,
   ProcessID, ProcessName, MachineType, MachineID, MachineProcessID, CapacityPerHour, TargetThisPeriod, TargetUntilPeriodEnd, TargetPerShift, TargetPerDay)
VALUES
  (@l, @gid, @cs, @wd, @sh, NULLIF(@hr,0), @wo, @st, @nik, @nama,
   @pid, @pname, @mt, NULLIF(@mid,''), NULLIF(@mpid,''), @cph, @tp, @tu, @ts, @td)`,
			sql.Named("l", lineID), sql.Named("gid", gccLineID), sql.Named("cs", codeSession),
			sql.Named("wd", workDate), sql.Named("sh", shiftNo), sql.Named("hr", req.OutputHour),
			sql.Named("wo", it.WoNo), sql.Named("st", it.Style), sql.Named("nik", it.NIK), sql.Named("nama", it.OperatorName),
			sql.Named("pid", it.ProcessID), sql.Named("pname", it.ProcessName), sql.Named("mt", it.MachineType),
			sql.Named("mid", it.MachineID), sql.Named("mpid", it.MachineProcessID),
			sql.Named("cph", it.CapacityPerHour), sql.Named("tp", it.TargetThisPeriod),
			sql.Named("tu", it.TargetUntilPeriodEnd), sql.Named("ts", it.TargetPerShift), sql.Named("td", it.TargetPerDay))
		if err != nil {
			slog.Error("sync GCC insert snapshot gagal", "error", err)
			http.Error(w, "gagal simpan snapshot target (pastikan sql/15_machine_id_gcc.sql sudah dijalankan): "+err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, "gagal commit transaksi sync GCC", http.StatusInternalServerError)
		return
	}

	slog.Info("GCC sync selesai", "line_id", lineID, "gcc_line_id", gccLineID, "session", codeSession, "operators", len(seenOp), "processes", len(order))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"code_session":     codeSession,
		"wo_no":            primaryWO,
		"style":            primaryStyle,
		"shift_no":         shiftNo,
		"operators_synced": len(seenOp),
		"processes_synced": len(order),
		"synced_at_wib":    time.Now().In(time.FixedZone("WIB", 7*3600)).Format("2006-01-02 15:04:05"),
	})
}
