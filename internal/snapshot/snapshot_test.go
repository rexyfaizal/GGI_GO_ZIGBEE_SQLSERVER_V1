package snapshot

import "testing"

func TestParseAuthAndOutput(t *testing.T) {
	var s State
	for _, b := range []string{
		`{"auth_event":1710000000000,"auth_action":1,"rfid_user":"0003829718"}`,
		`{"output_total":32}`,
	} {
		p, err := Parse([]byte(b))
		if err != nil {
			t.Fatal(err)
		}
		s.Merge(p)
	}
	if !s.WaitingAuth() && s.AuthAction != 1 {
		// After merge AuthAction still 1 until cleared by Go
	}
	if !s.HasRFID || s.RFIDCode != "0003829718" {
		t.Fatalf("RFID=%q", s.RFIDCode)
	}
	s.Login = 1
	s.HasLogin = true
	if !s.Complete() {
		t.Fatal("not complete")
	}
	id, err := s.RFID()
	if err != nil || id != "0003829718" {
		t.Fatalf("RFID=%q err=%v", id, err)
	}
}

func TestPendingRFIDAuth(t *testing.T) {
	var s State
	p, err := Parse([]byte(`{"auth_event":99,"auth_action":1,"rfid_user":"3829718"}`))
	if err != nil {
		t.Fatal(err)
	}
	s.Merge(p)
	if !s.WaitingAuth() {
		t.Fatal("expected waiting auth")
	}
	id, err := s.PendingRFID()
	if err != nil || id != "0003829718" {
		t.Fatalf("PendingRFID=%q err=%v", id, err)
	}
}

func TestRejectFraction(t *testing.T) {
	_, err := Parse([]byte(`{"output_total":1.5}`))
	if err == nil {
		t.Fatal("fraction accepted")
	}
}

func TestIEEE(t *testing.T) {
	if _, err := NormalizeIEEE("0x10bda3fffe9ebbc4"); err != nil {
		t.Fatal(err)
	}
}

func TestLoginStatusIgnored(t *testing.T) {
	var s State
	p, err := Parse([]byte(`{"output_total":5,"login_status":0}`))
	if err != nil {
		t.Fatal(err)
	}
	s.Login, s.HasLogin = 1, true
	s.Merge(p)
	if s.Login != 1 {
		t.Fatal("login_status dari Z2M tidak boleh menimpa status login service")
	}
}

func TestSaveableLogout(t *testing.T) {
	s := State{Total: 7, HasTotal: true, Login: 0, HasLogin: true}
	if !s.Saveable() {
		t.Fatal("logout tanpa RFID harus tetap bisa disimpan")
	}
	s.Login = 1
	if s.Saveable() {
		t.Fatal("login tanpa RFID tidak boleh disimpan")
	}
}

func TestZeroLoginIncomplete(t *testing.T) {
	s := State{Total: 1, Login: 0, HasTotal: true, HasLogin: true, RFIDCode: "0003829718", HasRFID: true}
	if s.Complete() {
		t.Fatal("login 0 should not be complete for SQL")
	}
}
