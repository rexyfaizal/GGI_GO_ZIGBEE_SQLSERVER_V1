package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// rfidEmployees mencari karyawan di dbo.employee berdasarkan NIK, nama, atau nomor RFID.
func (a *app) rfidEmployees(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	var rows *sql.Rows
	var err error
	if q == "" {
		rows, err = a.db.QueryContext(ctx, `
SELECT TOP (50)
       LTRIM(RTRIM(nik)), COALESCE(LTRIM(RTRIM(name)),''),
       COALESCE(LTRIM(RTRIM(branchdetail)),''), COALESCE(LTRIM(RTRIM(rfid_no)),'')
  FROM dbo.employee
 ORDER BY CASE WHEN NULLIF(LTRIM(RTRIM(rfid_no)),'') IS NULL THEN 1 ELSE 0 END, name`)
	} else {
		like := "%" + q + "%"
		rows, err = a.db.QueryContext(ctx, `
SELECT TOP (50)
       LTRIM(RTRIM(nik)), COALESCE(LTRIM(RTRIM(name)),''),
       COALESCE(LTRIM(RTRIM(branchdetail)),''), COALESCE(LTRIM(RTRIM(rfid_no)),'')
  FROM dbo.employee
 WHERE nik LIKE @like OR name LIKE @like OR rfid_no LIKE @like
 ORDER BY name`, sql.Named("like", like))
	}
	if err != nil {
		http.Error(w, "gagal membaca dbo.employee", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	type empItem struct {
		NIK     string `json:"nik"`
		Nama    string `json:"nama"`
		Factory string `json:"factory"`
		RFID    string `json:"rfid_no"`
	}
	items := make([]empItem, 0)
	for rows.Next() {
		var it empItem
		if err := rows.Scan(&it.NIK, &it.Nama, &it.Factory, &it.RFID); err == nil && it.NIK != "" {
			items = append(items, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// rfidAssign mendaftarkan, mengganti, atau mengosongkan nomor RFID karyawan di dbo.employee.
func (a *app) rfidAssign(w http.ResponseWriter, r *http.Request) {
	if !a.requireSPV(w, r) {
		return
	}
	var req struct {
		NIK  string `json:"nik"`
		RFID string `json:"rfid_no"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "body JSON tidak valid", http.StatusBadRequest)
		return
	}
	nik := strings.TrimSpace(req.NIK)
	rfid := strings.TrimSpace(req.RFID)
	if nik == "" {
		http.Error(w, "NIK wajib diisi", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	// Cek duplikat: jangan sampai 1 kartu RFID dipakai 2 karyawan berbeda
	if rfid != "" {
		var otherNik, otherName string
		err := a.db.QueryRowContext(ctx, `
SELECT TOP (1) LTRIM(RTRIM(nik)), COALESCE(LTRIM(RTRIM(name)),'')
  FROM dbo.employee
 WHERE LTRIM(RTRIM(rfid_no)) = @rfid AND LTRIM(RTRIM(nik)) <> @nik`,
			sql.Named("rfid", rfid), sql.Named("nik", nik)).Scan(&otherNik, &otherName)
		if err == nil && otherNik != "" {
			http.Error(w, fmt.Sprintf("RFID %s sudah terdaftar pada %s (%s)", rfid, otherName, otherNik), http.StatusConflict)
			return
		}
	}

	res, err := a.db.ExecContext(ctx, `
UPDATE dbo.employee
   SET rfid_no = NULLIF(@rfid, '')
 WHERE LTRIM(RTRIM(nik)) = @nik`,
		sql.Named("rfid", rfid), sql.Named("nik", nik))
	if err != nil {
		http.Error(w, "gagal menyimpan RFID ke dbo.employee", http.StatusInternalServerError)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.Error(w, "NIK tidak ditemukan di dbo.employee", http.StatusNotFound)
		return
	}

	// Sinkronkan juga ke dbo.Zigbee_LineOperator jika operator sedang aktif di line
	_, _ = a.db.ExecContext(ctx, `
UPDATE dbo.Zigbee_LineOperator
   SET RFID = NULLIF(@rfid, '')
 WHERE NIK = @nik AND ValidToUtc IS NULL`,
		sql.Named("rfid", rfid), sql.Named("nik", nik))

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"nik":     nik,
		"rfid_no": rfid,
	})
}
