// Package snapshot handles fields from ggi_sewing_output.js (custom cluster auth).
package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var ieeeRE = regexp.MustCompile(`^0x[0-9a-f]{16}$`)
var digits10 = regexp.MustCompile(`^[0-9]{10}$`)

// Partial is a JSON message from Zigbee2MQTT. Fields are pointers because
// report packets may contain only one field at a time.
//
// login_status sengaja TIDAK dibaca: nilainya di state Z2M bisa ditimpa sistem lain
// yang ikut menulis ke device. Status login dihitung service dari auth_action/auth_event.
type Partial struct {
	Total      *int64
	AuthAction *int64
	AuthEvent  *int64
	RFIDUser   *string
}

func parseNumber(raw json.RawMessage, min, max int64) (*int64, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) > 1 && raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		raw = []byte(s)
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid integer %s: %w", raw, err)
	}
	if n < min || n > max {
		return nil, fmt.Errorf("number %d out of range [%d,%d]", n, min, max)
	}
	return &n, nil
}

func parseString(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	s = strings.TrimSpace(s)
	return &s, nil
}

func Parse(data []byte) (Partial, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return Partial{}, fmt.Errorf("invalid json: %w", err)
	}
	var p Partial
	var err error
	if p.Total, err = parseNumber(m["output_total"], 0, 16000000); err != nil {
		return p, fmt.Errorf("output_total: %w", err)
	}
	if p.AuthAction, err = parseNumber(m["auth_action"], 0, 2); err != nil {
		return p, fmt.Errorf("auth_action: %w", err)
	}
	if p.AuthEvent, err = parseNumber(m["auth_event"], 0, 1<<62); err != nil {
		return p, fmt.Errorf("auth_event: %w", err)
	}
	if p.RFIDUser, err = parseString(m["rfid_user"]); err != nil {
		return p, fmt.Errorf("rfid_user: %w", err)
	}
	if p.Total == nil && p.AuthAction == nil && p.AuthEvent == nil && p.RFIDUser == nil {
		return p, errors.New("no GGI fields")
	}
	return p, nil
}

type State struct {
	Total         int64
	Login         int64
	RFIDCode      string
	AuthAction    int64
	AuthEvent     int64
	HasTotal      bool
	HasLogin      bool
	HasRFID       bool
	HasAuthAction bool
	HasAuthEvent  bool
}

func (s *State) Merge(p Partial) {
	if p.Total != nil {
		s.Total = *p.Total
		s.HasTotal = true
	}
	if p.RFIDUser != nil && *p.RFIDUser != "" {
		s.RFIDCode = normalizeRFID(*p.RFIDUser)
		s.HasRFID = s.RFIDCode != ""
	}
	if p.AuthAction != nil {
		s.AuthAction = *p.AuthAction
		s.HasAuthAction = true
	}
	if p.AuthEvent != nil {
		s.AuthEvent = *p.AuthEvent
		s.HasAuthEvent = true
	}
}

func normalizeRFID(raw string) string {
	digits := make([]byte, 0, 16)
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= '0' && c <= '9' {
			digits = append(digits, c)
		}
	}
	if len(digits) == 0 {
		return ""
	}
	s := string(digits)
	if len(s) > 10 {
		s = s[len(s)-10:]
	}
	for len(s) < 10 {
		s = "0" + s
	}
	if s == "0000000000" {
		return ""
	}
	return s
}

func (s State) Complete() bool {
	return s.HasTotal && s.HasLogin && s.HasRFID && s.Login == 1
}

// Saveable: cukup data untuk dikirim ke SQL. Login=0 (logout) juga disimpan
// supaya DeviceState ikut logout dan LastSeen tetap segar.
func (s State) Saveable() bool {
	return s.HasTotal && s.HasLogin && (s.Login == 0 || s.HasRFID)
}

func (s State) WaitingAuth() bool {
	return s.HasAuthEvent && s.HasAuthAction && s.AuthAction == 1 && s.HasRFID && s.RFIDCode != ""
}

func (s State) RFIDValue() (string, error) {
	if !s.HasRFID || s.RFIDCode == "" {
		return "", errors.New("no RFID")
	}
	if !digits10.MatchString(s.RFIDCode) {
		return "", fmt.Errorf("invalid RFID %q", s.RFIDCode)
	}
	return s.RFIDCode, nil
}

func (s State) RFID() (string, error) {
	if !s.Complete() {
		return "", errors.New("incomplete snapshot")
	}
	return s.RFIDValue()
}

func (s State) PendingRFID() (string, error) {
	if !s.WaitingAuth() {
		return "", errors.New("not waiting auth")
	}
	return s.RFIDValue()
}

func NormalizeIEEE(x string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(x))
	if !ieeeRE.MatchString(v) {
		return "", fmt.Errorf("invalid IEEE address: %q", x)
	}
	return v, nil
}
