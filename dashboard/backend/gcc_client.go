package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type gccLineItem struct {
	ID    int    `json:"id"`
	Sub   string `json:"sub"`
	Line  string `json:"line"`
	Label string `json:"label"`
}

type gccSessionItem struct {
	CodeSession string `json:"code_session"`
	Status      string `json:"status"`
	Page        string `json:"page"`
	WorkOrderNo string `json:"work_order_no"`
	LineID      int    `json:"line_id"`
	LineName    string `json:"line_name"`
	Branch      string `json:"branch"`
	StartedOn   string `json:"started_on"`
}

type gccTargetRow struct {
	OperatorNo            int     `json:"operator_no"`
	EmployeeID            string  `json:"employee_id"`
	EmployeeName          string  `json:"employee_name"`
	ProcessID             int64   `json:"process_id"`
	SourceProcessID       int64   `json:"source_process_id"`
	ProcessName           string  `json:"process_name"`
	LineID                int     `json:"line_id"`
	ProcessAssignmentType string  `json:"process_assignment_type"`
	CapacityPcsPerHour    float64 `json:"capacity_pcs_per_hour"`
	TargetThisPeriod      int     `json:"target_pcs_this_period"`
	TargetUntilPeriodEnd  int     `json:"target_pcs_until_period_end"`
	TargetPerShift        int     `json:"target_pcs_per_shift"`
	Area                  string  `json:"area"`
	MachineType           string  `json:"machine_type"`
	MachineID             string  `json:"machine_id"`
	MachineProcessID      string  `json:"machine_process_id"`
}

type gccWorkOrder struct {
	WorkOrderNo string `json:"work_order_no"`
	LineID      int    `json:"line_id"`
	LineLabel   string `json:"line_label"`
	Style       string `json:"style"`
	BuyerName   string `json:"buyer_name"`
	Status      string `json:"status"`
	SessionWO   bool   `json:"session_wo"`
	SmvTarget   *struct {
		Style         string         `json:"style"`
		LineID        int            `json:"line_id"`
		TargetPerDay  int            `json:"target_pcs_per_day"`
		TargetPerHour float64        `json:"capacity_pcs_per_hour"`
		Targets       []gccTargetRow `json:"targets"`
	} `json:"smv_target"`
}

type gccTargetsResp struct {
	Status          bool           `json:"status"`
	CodeSession     string         `json:"code_session"`
	StatusBalancing string         `json:"status_balancing"`
	WorkDate        string         `json:"work_date"`
	ShiftNo         int            `json:"shift_no"`
	OutputHour      int            `json:"output_hour"`
	WorkOrder       []gccWorkOrder `json:"work_order"`
}

func (a *app) gccDoGET(ctx context.Context, path string, q url.Values, out any) error {
	return a.gccDo(ctx, http.MethodGet, path, q, nil, out)
}

func (a *app) gccDoPOST(ctx context.Context, path string, payload any, out any) error {
	return a.gccDo(ctx, http.MethodPost, path, nil, payload, out)
}

func (a *app) gccDo(ctx context.Context, method, path string, q url.Values, payload any, out any) error {
	base := strings.TrimRight(a.cfg.GCCAPIBase, "/")
	if base == "" {
		return errors.New("GCC_API_BASE belum diatur di .env")
	}
	if a.cfg.GCCAPIKey == "" {
		return errors.New("GCC_API_KEY belum diatur di .env")
	}
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("GCC-API-KEY", a.cfg.GCCAPIKey)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client := &http.Client{Timeout: 15 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("gagal hubungi API GCC: %w", err)
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return fmt.Errorf("API GCC HTTP %d: %s", res.StatusCode, msg)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("gagal parse JSON GCC: %w", err)
	}
	return nil
}

func (a *app) fetchGccLines(ctx context.Context, sub string) ([]gccLineItem, error) {
	q := url.Values{}
	if strings.TrimSpace(sub) != "" {
		q.Set("sub", strings.TrimSpace(sub))
	}
	var resp struct {
		OK       bool                     `json:"ok"`
		Branches map[string][]gccLineItem `json:"branches"`
	}
	if err := a.gccDoGET(ctx, "/api/mcp/smv-balancing/lines", q, &resp); err != nil {
		return nil, err
	}
	items := make([]gccLineItem, 0)
	for _, list := range resp.Branches {
		items = append(items, list...)
	}
	return items, nil
}

func (a *app) fetchGccSessions(ctx context.Context, woNo string, gccLineID int) ([]gccSessionItem, error) {
	q := url.Values{}
	q.Set("work_order_no", strings.TrimSpace(woNo))
	q.Set("line_id", strconv.Itoa(gccLineID))
	q.Set("status", "active")

	var resp struct {
		Status   bool             `json:"status"`
		Total    int              `json:"total"`
		Sessions []gccSessionItem `json:"sessions"`
	}
	if err := a.gccDoGET(ctx, "/api/prd/smv/realtime/sessions", q, &resp); err != nil {
		return nil, err
	}
	return resp.Sessions, nil
}

// gccLoadWO = satu WO dari endpoint multi-line/load-data (daftar WO per line dalam rentang tanggal).
type gccLoadWO struct {
	WoNo          string `json:"wo_no"`
	BuyerName     string `json:"buyer_name"`
	Style         string `json:"style"`
	StartDate     string `json:"start_date"`
	FinishDate    string `json:"finish_date"`
	TransactionID string `json:"transaction_id"`
}

type gccLoadLine struct {
	LineID     int         `json:"line_id"`
	Label      string      `json:"label"`
	WorkOrders []gccLoadWO `json:"work_orders"`
}

type gccLoadDataResp struct {
	OK    bool          `json:"ok"`
	Lines []gccLoadLine `json:"lines"`
}

// fetchGccLoadData mengambil daftar WO per line GCC pada rentang tanggal (POST /multi-line/load-data).
func (a *app) fetchGccLoadData(ctx context.Context, gccLineIDs []int, dateFrom, dateTo string) (gccLoadDataResp, error) {
	body := map[string]any{
		"date_from": dateFrom,
		"date_to":   dateTo,
		"lines":     gccLineIDs,
	}
	var resp gccLoadDataResp
	if err := a.gccDoPOST(ctx, "/api/mcp/smv-balancing/multi-line/load-data", body, &resp); err != nil {
		return gccLoadDataResp{}, err
	}
	return resp, nil
}

// fetchGccTargets tidak mengirim shift_no: GCC menentukan shift dari sesi (shift yang dipakai ada di respons shift_no).
func (a *app) fetchGccTargets(ctx context.Context, codeSession string, outputHour int) (gccTargetsResp, error) {
	q := url.Values{}
	q.Set("code_session", strings.TrimSpace(codeSession))
	if outputHour > 0 {
		q.Set("output_hour", strconv.Itoa(outputHour))
	}
	q.Set("include_help", "1")
	q.Set("guide", "false")
	q.Set("page", "multi_line")

	var resp gccTargetsResp
	if err := a.gccDoGET(ctx, "/api/prd/smv/realtime/targets", q, &resp); err != nil {
		return gccTargetsResp{}, err
	}
	return resp, nil
}
