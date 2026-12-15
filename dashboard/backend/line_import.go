package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// locOperatorsImport mengimpor banyak operator + proses sekaligus ke satu line (dari Excel).
// Format request: { "rows": [ { "nik": "92200244", "proses": "Heat Press Plaket Body 2" }, ... ] }
func (a *app) locOperatorsImport(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	lineID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || lineID <= 0 {
		http.Error(w, "id line tidak valid", http.StatusBadRequest)
		return
	}
	var req struct {
		Rows []struct {
			NIK    string `json:"nik"`
			Proses string `json:"proses"`
		} `json:"rows"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "body JSON tidak valid", http.StatusBadRequest)
		return
	}
	if len(req.Rows) == 0 {
		http.Error(w, "file Excel tidak berisi data operator", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// Ambil WO aktif di line & peta prosesnya (nama_proses lowercase -> info)
	var activeWO string
	_ = a.db.QueryRowContext(ctx,
		`SELECT TOP (1) WoNo FROM dbo.Zigbee_LineWO WHERE LineID=@l AND ValidToUtc IS NULL`,
		sql.Named("l", lineID)).Scan(&activeWO)

	type smvInfo struct {
		ID     int64
		Name   string
		Target float64
	}
	procMap := map[string]smvInfo{}
	if activeWO != "" {
		prows, err := a.db.QueryContext(ctx, `
SELECT p.id, LTRIM(RTRIM(p.nama_proses)),
       CASE WHEN p.smv > 0 THEN ROUND(60.0 / p.smv, 1) ELSE 0 END
  FROM dbo.gcc_smv_process p
  JOIN dbo.gcc_smv_header h ON h.id = p.smv_header_id
 WHERE LTRIM(RTRIM(h.wo_no)) = @wo`, sql.Named("wo", activeWO))
		if err == nil {
			defer prows.Close()
			for prows.Next() {
				var p smvInfo
				if prows.Scan(&p.ID, &p.Name, &p.Target) == nil && p.ID > 0 {
					procMap[strings.ToLower(p.Name)] = p
				}
			}
		}
	}

	addedOps := 0
	addedProcs := 0
	errList := make([]string, 0)

	for idx, row := range req.Rows {
		rowNum := idx + 2 // baris Excel (baris 1 = header)
		nik := strings.TrimSpace(row.NIK)
		proses := strings.TrimSpace(row.Proses)
		if nik == "" {
			continue
		}

		// 1. Cek karyawan di dbo.employee
		var nama, rfid string
		err := a.db.QueryRowContext(ctx, `
SELECT TOP (1) COALESCE(LTRIM(RTRIM(name)),''), COALESCE(LTRIM(RTRIM(rfid_no)),'')
  FROM dbo.employee
 WHERE LTRIM(RTRIM(nik)) = @nik`, sql.Named("nik", nik)).Scan(&nama, &rfid)
		if err != nil {
			errList = append(errList, fmt.Sprintf("Baris %d: NIK %s tidak ditemukan di dbo.employee", rowNum, nik))
			continue
		}

		// 2. Pastikan operator ada di line ini
		var curLineID int
		err = a.db.QueryRowContext(ctx, `
SELECT TOP (1) LineID FROM dbo.Zigbee_LineOperator
 WHERE NIK = @nik AND ValidToUtc IS NULL`, sql.Named("nik", nik)).Scan(&curLineID)
		if err == sql.ErrNoRows {
			_, err = a.db.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_LineOperator (LineID, NIK, Nama, RFID, UpdatedBy)
VALUES (@l, @nik, @nama, NULLIF(@rfid,''), 'import-excel')`,
				sql.Named("l", lineID), sql.Named("nik", nik), sql.Named("nama", nama), sql.Named("rfid", rfid))
			if err != nil {
				errList = append(errList, fmt.Sprintf("Baris %d: gagal tambah NIK %s", rowNum, nik))
				continue
			}
			addedOps++
		} else if err == nil && curLineID != lineID {
			// Pindah dari line lama -> tutup line lama + proses lama, lalu masukkan ke line ini
			_, _ = a.db.ExecContext(ctx,
				`UPDATE dbo.Zigbee_LineOperator SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND ValidToUtc IS NULL`,
				sql.Named("nik", nik))
			_, _ = a.db.ExecContext(ctx,
				`UPDATE dbo.Zigbee_OperatorProcess SET ValidToUtc=SYSUTCDATETIME() WHERE NIK=@nik AND ValidToUtc IS NULL`,
				sql.Named("nik", nik))
			_, err = a.db.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_LineOperator (LineID, NIK, Nama, RFID, UpdatedBy)
VALUES (@l, @nik, @nama, NULLIF(@rfid,''), 'import-excel')`,
				sql.Named("l", lineID), sql.Named("nik", nik), sql.Named("nama", nama), sql.Named("rfid", rfid))
			if err != nil {
				errList = append(errList, fmt.Sprintf("Baris %d: gagal pindah NIK %s", rowNum, nik))
				continue
			}
			addedOps++
		}

		// 3. Jika kolom Proses diisi, tambahkan proses (multi-proses aman)
		if proses != "" {
			if activeWO == "" {
				errList = append(errList, fmt.Sprintf("Baris %d: line belum punya WO aktif untuk proses '%s'", rowNum, proses))
				continue
			}
			sp, ok := procMap[strings.ToLower(proses)]
			if !ok {
				errList = append(errList, fmt.Sprintf("Baris %d: proses '%s' tidak ada di WO %s", rowNum, proses, activeWO))
				continue
			}
			var exists int
			_ = a.db.QueryRowContext(ctx, `
SELECT COUNT(1) FROM dbo.Zigbee_OperatorProcess
 WHERE NIK = @nik AND SmvProcessID = @pid AND ValidToUtc IS NULL`,
				sql.Named("nik", nik), sql.Named("pid", sp.ID)).Scan(&exists)
			if exists == 0 {
				_, err = a.db.ExecContext(ctx, `
INSERT INTO dbo.Zigbee_OperatorProcess (LineID, NIK, WoNo, SmvProcessID, NamaProses, TargetPerHour, UpdatedBy)
VALUES (@l, @nik, @wo, @pid, @pname, @tgt, 'import-excel')`,
					sql.Named("l", lineID), sql.Named("nik", nik), sql.Named("wo", activeWO),
					sql.Named("pid", sp.ID), sql.Named("pname", sp.Name), sql.Named("tgt", sp.Target))
				if err != nil {
					errList = append(errList, fmt.Sprintf("Baris %d: gagal set proses '%s' untuk NIK %s", rowNum, proses, nik))
					continue
				}
				addedProcs++
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"added_operators": addedOps,
		"added_processes": addedProcs,
		"errors":          errList,
	})
}
