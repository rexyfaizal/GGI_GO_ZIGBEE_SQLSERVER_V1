package main

import (
	"context"
	"database/sql"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// opRow = satu baris operator pada satu tanggal, sudah digabung dengan data Location.
// Machine = nama alat Zigbee; MachineType = jenis mesin dari gcc_smv_process.mesin.
// LoginState: "Login" / "No login" untuk hari ini, "" untuk tanggal lampau (tidak diketahui).
type opRow struct {
	Factory, Line, LineType, WoNo, Machine, NIK, Name, Process, MachineType string
	Out                                                                     int64
	TargetPerHour                                                           float64 // 0 = belum ada
	LoginState                                                              string
	SmvProcessID                                                            int64 // 0 = belum ada proses
}

type placement struct {
	Factory, Line, LineType, WoNo, Name, Process, MachineType string
	TargetPerHour                                             float64
	SmvProcessID                                              int64 // 0 = belum ada proses
}

// collected = baris operator + ringkasan login (hanya terisi untuk hari ini).
type collected struct {
	Rows       []opRow
	LoginNow   int
	Registered int
}

func todayWIB() string {
	return time.Now().In(time.FixedZone("WIB", 7*3600)).Format("2006-01-02")
}

// lineLabel = nama yang tampil di dashboard, mis. "GM1 · Line 01".
func lineLabel(factory, line string) string {
	line = strings.TrimSpace(line)
	if line == "" {
		return "Line UNASSIGNED"
	}
	if f := strings.TrimSpace(factory); f != "" {
		return f + " · " + line
	}
	return line
}

func (a *app) rowTarget(r opRow) int64 {
	if r.TargetPerHour <= 0 {
		return 0
	}
	return int64(math.Round(r.TargetPerHour * a.cfg.WorkHours))
}

// currentPlacements membaca penempatan operator SEKARANG dari menu Location (peta NIK -> semua proses aktif).
// Satu operator bisa punya banyak proses; tiap proses menjadi satu placement (urut sesuai ValidFromUtc).
// Gagal membaca (mis. tabel belum dibuat) tidak menggagalkan dashboard.
func (a *app) currentPlacements(ctx context.Context) map[string][]placement {
	out := map[string][]placement{}
	rows, err := a.db.QueryContext(ctx, `
SELECT LTRIM(RTRIM(o.NIK)), COALESCE(o.Nama,''), COALESCE(l.Factory,''), l.LineName, COALESCE(l.LineType,''), COALESCE(w.WoNo,''),
       COALESCE(p.NamaProses,''), p.TargetPerHour,
       COALESCE(NULLIF(LTRIM(RTRIM(p.MachineType)),''), LTRIM(RTRIM(sp.mesin)), ''), p.SmvProcessID
  FROM dbo.Zigbee_LineOperator o
  JOIN dbo.Zigbee_Line l ON l.LineID=o.LineID
  LEFT JOIN dbo.Zigbee_LineWO w ON w.LineID=o.LineID AND w.ValidToUtc IS NULL
  LEFT JOIN dbo.Zigbee_OperatorProcess p ON p.NIK=o.NIK AND p.ValidToUtc IS NULL
  LEFT JOIN dbo.gcc_smv_process sp ON sp.id=p.SmvProcessID
 WHERE o.ValidToUtc IS NULL
 ORDER BY LTRIM(RTRIM(o.NIK)), p.ValidFromUtc, p.ID`)
	if err != nil {
		slog.Warn("placement query gagal (jalankan sql/06-10?)", "error", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var nik string
		var pl placement
		var tgt sql.NullFloat64
		var procID sql.NullInt64
		if err := rows.Scan(&nik, &pl.Name, &pl.Factory, &pl.Line, &pl.LineType, &pl.WoNo, &pl.Process, &tgt, &pl.MachineType, &procID); err != nil {
			slog.Warn("placement scan gagal", "error", err)
			return out
		}
		pl.TargetPerHour = tgt.Float64
		pl.SmvProcessID = procID.Int64
		out[nik] = append(out[nik], pl)
	}
	return out
}

func (a *app) lineTypeMap(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := a.db.QueryContext(ctx, `SELECT COALESCE(Factory,''), LineName, COALESCE(LineType,'') FROM dbo.Zigbee_Line WHERE Active=1`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var f, n, t string
		if err := rows.Scan(&f, &n, &t); err == nil && t != "" {
			out[lineLabel(f, n)] = t
		}
	}
	return out
}

// styleByWO = style per WO dari dbo.Zigbee_LineWO (prioritas, termasuk hasil sync GCC) dan fallback dbo.gcc_smv_process.
func (a *app) styleByWO(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := a.db.QueryContext(ctx, `
SELECT COALESCE(LTRIM(RTRIM(wo_no)),''), COALESCE(MAX(LTRIM(RTRIM(style))),'')
  FROM dbo.gcc_smv_process
 GROUP BY COALESCE(LTRIM(RTRIM(wo_no)),'')`)
	if err == nil {
		for rows.Next() {
			var wo, style string
			if err := rows.Scan(&wo, &style); err == nil && wo != "" && style != "" {
				out[wo] = style
			}
		}
		rows.Close()
	}
	rows2, err := a.db.QueryContext(ctx, `
SELECT COALESCE(LTRIM(RTRIM(WoNo)),''), COALESCE(MAX(LTRIM(RTRIM(Style))),'')
  FROM dbo.Zigbee_LineWO
 WHERE Style IS NOT NULL AND LTRIM(RTRIM(Style)) <> ''
 GROUP BY COALESCE(LTRIM(RTRIM(WoNo)),'')`)
	if err == nil {
		for rows2.Next() {
			var wo, style string
			if err := rows2.Scan(&wo, &style); err == nil && wo != "" && style != "" {
				out[wo] = style
			}
		}
		rows2.Close()
	}
	return out
}

type loginInfo struct {
	Machine string
	Online  bool // true bila alat masih aktif dalam 10 menit terakhir
}

// loggedIn membaca operator yang sedang login di alat: NIK -> status alat.
// Alat dianggap "Offline" bila tidak ada kabar > 600 detik (10 menit).
func (a *app) loggedIn(ctx context.Context) map[string]loginInfo {
	out := map[string]loginInfo{}
	rows, err := a.db.QueryContext(ctx, `
SELECT COALESCE(s.FriendlyName,''), COALESCE(e.nik,''),
       CASE WHEN DATEDIFF(SECOND, s.LastSeenUtc, SYSUTCDATETIME()) <= 600 THEN 1 ELSE 0 END
  FROM dbo.Zigbee_DeviceState s
  OUTER APPLY (SELECT TOP (1) LTRIM(RTRIM(nik)) AS nik
                 FROM dbo.employee WHERE LTRIM(RTRIM(rfid_no))=s.LastRFID) e
 WHERE s.LastLogin=1 AND s.LastRFID IS NOT NULL`)
	if err != nil {
		slog.Warn("query operator login gagal", "error", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var machine, nik string
		var online int
		if err := rows.Scan(&machine, &nik, &online); err != nil {
			break
		}
		if nik != "" {
			prev, exists := out[nik]
			if !exists || (!prev.Online && online == 1) {
				out[nik] = loginInfo{Machine: machine, Online: online == 1}
			}
		}
	}
	return out
}

// collect menggabungkan output (ACCEPTED) pada tanggal tsb dengan penempatan Location.
//   - Baris output yang Line-nya kosong (masuk sebelum SPV menempatkan operator) memakai
//     penempatan operator saat ini.
//   - Hari ini: semua operator terdaftar di Location + yang sedang login ikut tampil
//     (output 0 bila belum ada) dan diberi status Login / No login.
//   - Tanggal lampau: hanya operator yang punya output, status login tidak diketahui.
func (a *app) collect(ctx context.Context, date string) (collected, error) {
	res, err := a.collectRows(ctx, date)
	if err != nil {
		return collected{}, err
	}
	if date != todayWIB() {
		return collected{Rows: res.rows}, nil
	}

	login := a.loggedIn(ctx)
	rows := res.rows
	// Setiap proses aktif operator tampil, walau belum ada output (0 pcs).
	for nik, pls := range res.place {
		for _, pl := range pls {
			key := procKey(nik, pl.SmvProcessID)
			if res.seenProc[key] {
				continue
			}
			if pl.SmvProcessID == 0 && res.seen[nik] {
				continue // operator sudah punya output tanpa proses; jangan duplikasi
			}
			rows = append(rows, opRow{
				Factory: pl.Factory, Line: pl.Line, LineType: pl.LineType, WoNo: pl.WoNo, NIK: nik, Name: pl.Name,
				Process: pl.Process, MachineType: pl.MachineType, TargetPerHour: pl.TargetPerHour,
				SmvProcessID: pl.SmvProcessID,
			})
			res.seenProc[key] = true
			res.seen[nik] = true
		}
	}
	for nik, info := range login {
		if res.seen[nik] {
			continue
		}
		rows = append(rows, opRow{Machine: info.Machine, NIK: nik, Name: a.employeeName(ctx, nik)})
		res.seen[nik] = true
	}
	loginNow := 0
	for _, info := range login {
		if info.Online {
			loginNow++
		}
	}
	for i := range rows {
		rows[i].LoginState = "No login"
		if info, ok := login[rows[i].NIK]; ok {
			if info.Online {
				rows[i].LoginState = "Login"
			} else {
				rows[i].LoginState = "Offline"
			}
			if rows[i].Machine == "" {
				rows[i].Machine = info.Machine
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		li, lj := lineLabel(rows[i].Factory, rows[i].Line), lineLabel(rows[j].Factory, rows[j].Line)
		if li != lj {
			return li < lj
		}
		if (rows[i].LoginState == "Login") != (rows[j].LoginState == "Login") {
			return rows[i].LoginState == "Login"
		}
		return rows[i].Name < rows[j].Name
	})
	return collected{Rows: rows, LoginNow: loginNow, Registered: len(res.place)}, nil
}

func (a *app) employeeName(ctx context.Context, nik string) string {
	var name string
	_ = a.db.QueryRowContext(ctx,
		`SELECT TOP (1) LTRIM(RTRIM(name)) FROM dbo.employee WHERE LTRIM(RTRIM(nik))=@nik`,
		sql.Named("nik", nik)).Scan(&name)
	return name
}

type rawRows struct {
	rows     []opRow
	place    map[string][]placement
	seen     map[string]bool // NIK yang sudah punya baris (output / penempatan)
	seenProc map[string]bool // pasangan NIK|SmvProcessID yang sudah punya baris
}

// procKey = kunci unik satu proses milik satu operator.
func procKey(nik string, procID int64) string {
	return nik + "|" + strconv.FormatInt(procID, 10)
}

// matchPlacement memilih penempatan untuk baris output: proses yang sama bila ada,
// selain itu proses pertama operator (perilaku lama).
func matchPlacement(list []placement, procID int64) (placement, bool) {
	if len(list) == 0 {
		return placement{}, false
	}
	if procID > 0 {
		for _, p := range list {
			if p.SmvProcessID == procID {
				return p, true
			}
		}
	}
	return list[0], true
}

func (a *app) collectRows(ctx context.Context, date string) (rawRows, error) {
	rows, err := a.db.QueryContext(ctx, `
SELECT COALESCE(o.Factory,''), COALESCE(o.Line,''), COALESCE(o.WoNo,''), COALESCE(o.FriendlyName,''),
       COALESCE(o.NIK,''), COALESCE(o.Nama,''), COALESCE(o.Proses,''), COALESCE(LTRIM(RTRIM(sp.mesin)),''),
       MAX(o.TargetPerHour), COALESCE(SUM(o.QtyDelta),0), COALESCE(o.SmvProcessID,0)
  FROM dbo.Zigbee_OutputLog o
  LEFT JOIN dbo.gcc_smv_process sp ON sp.id=o.SmvProcessID
 WHERE o.BusinessDateWIB=@date AND o.RecordStatus='ACCEPTED'
 GROUP BY COALESCE(o.Factory,''), COALESCE(o.Line,''), COALESCE(o.WoNo,''), COALESCE(o.FriendlyName,''),
          COALESCE(o.NIK,''), COALESCE(o.Nama,''), COALESCE(o.Proses,''), COALESCE(LTRIM(RTRIM(sp.mesin)),''),
          COALESCE(o.SmvProcessID,0)
 ORDER BY COALESCE(o.Line,''), COALESCE(o.Nama,''), COALESCE(o.NIK,'')`, sql.Named("date", date))
	if err != nil {
		return rawRows{}, err
	}
	defer rows.Close()

	place := a.currentPlacements(ctx)
	ltMap := a.lineTypeMap(ctx)
	result := make([]opRow, 0)
	seenNIK := map[string]bool{}
	seenProc := map[string]bool{}
	for rows.Next() {
		var r opRow
		var tgt sql.NullFloat64
		if err := rows.Scan(&r.Factory, &r.Line, &r.WoNo, &r.Machine, &r.NIK, &r.Name, &r.Process, &r.MachineType, &tgt, &r.Out, &r.SmvProcessID); err != nil {
			return rawRows{}, err
		}
		r.TargetPerHour = tgt.Float64
		if pl, ok := matchPlacement(place[r.NIK], r.SmvProcessID); ok {
			if r.Line == "" { // masuk sebelum ditempatkan -> pakai penempatan sekarang
				r.Factory, r.Line = pl.Factory, pl.Line
			}
			if r.Line == pl.Line {
				if r.LineType == "" {
					r.LineType = pl.LineType
				}
				if r.WoNo == "" {
					r.WoNo = pl.WoNo
				}
				if r.Process == "" {
					r.Process = pl.Process
					r.MachineType = pl.MachineType
				}
				if r.TargetPerHour == 0 {
					r.TargetPerHour = pl.TargetPerHour
				}
			}
		}
		if r.LineType == "" {
			r.LineType = ltMap[lineLabel(r.Factory, r.Line)]
		}
		seenNIK[r.NIK] = true
		seenProc[procKey(r.NIK, r.SmvProcessID)] = true
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		return rawRows{}, err
	}
	return rawRows{rows: result, place: place, seen: seenNIK, seenProc: seenProc}, nil
}

type lineAgg struct {
	Label     string
	Factory   string
	LineType  string
	WoNo      string
	Out       int64
	Target    int64
	Operators map[string]bool
}

// aggregateLines mengelompokkan baris per line. Target line = jumlah target operator
// (satu kali per NIK); jika belum ada proses/target sama sekali, pakai target default.
func (a *app) aggregateLines(rows []opRow) []*lineAgg {
	byLabel := map[string]*lineAgg{}
	perNIK := map[string]map[string]int64{}
	order := make([]string, 0)
	for _, r := range rows {
		label := lineLabel(r.Factory, r.Line)
		g, ok := byLabel[label]
		if !ok {
			g = &lineAgg{Label: label, Factory: r.Factory, LineType: r.LineType, Operators: map[string]bool{}}
			byLabel[label] = g
			perNIK[label] = map[string]int64{}
			order = append(order, label)
		}
		g.Out += r.Out
		if g.LineType == "" {
			g.LineType = r.LineType
		}
		if g.WoNo == "" {
			g.WoNo = r.WoNo
		}
		if r.NIK != "" {
			g.Operators[r.NIK] = true
			if t := a.rowTarget(r); t > perNIK[label][r.NIK] {
				perNIK[label][r.NIK] = t
			}
		}
	}
	sort.Strings(order)
	out := make([]*lineAgg, 0, len(order))
	for _, label := range order {
		g := byLabel[label]
		for _, t := range perNIK[label] {
			g.Target += t
		}
		if g.Target <= 0 {
			g.Target = a.cfg.DefaultLineTarget
		}
		out = append(out, g)
	}
	return out
}

func dashFail(w http.ResponseWriter, err error) {
	slog.Error("dashboard query gagal", "error", err)
	msg := "database unavailable"
	if strings.Contains(err.Error(), "Invalid column name") {
		msg = "kolom output belum ada: jalankan sql/09_output_location_link.sql di SSMS"
	}
	http.Error(w, msg, http.StatusServiceUnavailable)
}

func (a *app) summary(w http.ResponseWriter, r *http.Request) {
	date, err := parseDate(r.URL.Query().Get("date"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	data, err := a.collect(ctx, date)
	if err != nil {
		dashFail(w, err)
		return
	}
	lines := a.aggregateLines(data.Rows)
	var total, target int64
	for _, g := range lines {
		total += g.Out
		target += g.Target
	}
	if len(lines) == 0 {
		target = a.cfg.DefaultTargetTotal
	}

	var review int64
	_ = a.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(QtyDelta),0) FROM dbo.Zigbee_OutputLog
 WHERE BusinessDateWIB=@date AND RecordStatus='UNASSIGNED'`, sql.Named("date", date)).Scan(&review)

	writeJSON(w, http.StatusOK, map[string]any{
		"date":                date,
		"output_final_pcs":    total,
		"output_review_pcs":   review,
		"target_total_pcs":    target,
		"achievement_pct":     safePct(total, target),
		"is_today":            date == todayWIB(),
		"operator_login_now":  data.LoginNow,
		"operator_registered": data.Registered,
		"work_hours":          a.cfg.WorkHours,
	})
}

func (a *app) lines(w http.ResponseWriter, r *http.Request) {
	date, err := parseDate(r.URL.Query().Get("date"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	data, err := a.collect(ctx, date)
	if err != nil {
		dashFail(w, err)
		return
	}
	type lineItem struct {
		Line         string  `json:"line"`
		Factory      string  `json:"factory"`
		LineType     string  `json:"line_type"`
		WoNo         string  `json:"wo_no"`
		OutputPCS    int64   `json:"output_pcs"`
		TargetPCS    int64   `json:"target_pcs"`
		Achievement  float64 `json:"achievement_pct"`
		OperatorSeen int64   `json:"operator_seen"`
	}
	items := make([]lineItem, 0)
	for _, g := range a.aggregateLines(data.Rows) {
		items = append(items, lineItem{
			Line: g.Label, Factory: g.Factory, LineType: g.LineType, WoNo: g.WoNo,
			OutputPCS: g.Out, TargetPCS: g.Target,
			Achievement:  safePct(g.Out, g.Target),
			OperatorSeen: int64(len(g.Operators)),
		})
	}
	if len(items) == 0 {
		items = append(items, lineItem{Line: "Line UNASSIGNED", TargetPCS: a.cfg.DefaultLineTarget})
	}
	writeJSON(w, http.StatusOK, map[string]any{"date": date, "items": items})
}

func (a *app) machines(w http.ResponseWriter, r *http.Request) {
	date, err := parseDate(r.URL.Query().Get("date"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	filterLine := strings.TrimSpace(r.URL.Query().Get("line"))
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	data, err := a.collect(ctx, date)
	if err != nil {
		dashFail(w, err)
		return
	}

	type machine struct {
		ID            string  `json:"id"`
		Line          string  `json:"line"`
		LineType      string  `json:"line_type"`
		WoNo          string  `json:"wo_no"`
		Machine       string  `json:"machine"`
		Style         string  `json:"style"`
		NIK           string  `json:"nik"`
		Name          string  `json:"name"`
		Process       string  `json:"process"`
		ProcessID     int64   `json:"process_id"`
		MachineType   string  `json:"mesin"`
		Login         string  `json:"login"`
		OutputPCS     int64   `json:"output_pcs"`
		TargetPCS     int64   `json:"target_pcs"`
		TargetPerHour float64 `json:"target_per_hour"`
		Status        string  `json:"status"`
		Achievement   float64 `json:"achievement_pct"`
	}
	styles := a.styleByWO(ctx)
	items := make([]machine, 0)
	idUsed := map[string]int{}
	idx := 1
	for _, r := range data.Rows {
		label := lineLabel(r.Factory, r.Line)
		if filterLine != "" && label != filterLine {
			continue
		}
		target := a.rowTarget(r)
		if target <= 0 {
			target = a.cfg.DefaultLineTarget
		}
		id := "M-" + strconv.Itoa(idx)
		idx++
		if r.NIK != "" {
			id = "NIK-" + r.NIK
			if r.SmvProcessID > 0 {
				id += "-" + strconv.FormatInt(r.SmvProcessID, 10)
			}
		}
		idUsed[id]++
		if idUsed[id] > 1 {
			id += "-" + strconv.Itoa(idUsed[id])
		}
		items = append(items, machine{
			ID: id, Line: label, LineType: r.LineType, WoNo: r.WoNo,
			Machine: defaultString(r.Machine, "GGI Zigbee Node"),
			NIK:     r.NIK, Name: r.Name, Process: r.Process, ProcessID: r.SmvProcessID,
			MachineType: r.MachineType, Login: r.LoginState,
			OutputPCS: r.Out, TargetPCS: target, TargetPerHour: r.TargetPerHour,
			Status:      calcStatus(r.Out, target, r.Process),
			Achievement: safePct(r.Out, target),
			Style:       styles[strings.TrimSpace(r.WoNo)],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"date": date, "line": filterLine, "items": items})
}
