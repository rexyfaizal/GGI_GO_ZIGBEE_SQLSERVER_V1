package main

import "testing"

func TestRegistryBridgeAndTopic(t *testing.T) {
	r := newDeviceRegistry([]string{"GGI_SEWING_OUTPUT_C6"}, nil)
	payload := []byte(`[
	  {"ieee_address":"0x10bda3fffe9ebbc4","friendly_name":"GGI_SW_OUT_TEST_01","model_id":"GGI_SEWING_OUTPUT_C6","type":"EndDevice"},
	  {"ieee_address":"0xaaaaaaaaaaaaaaaa","friendly_name":"GGI_SW_OUT_TEST_02","model_id":"GGI_SEWING_OUTPUT_C6","type":"EndDevice"},
	  {"ieee_address":"0xbbbbbbbbbbbbbbbb","friendly_name":"0xbbbbbbbbbbbbbbbb","model_id":"SIMON","type":"Router"}
	]`)
	if n := r.updateFromBridge(payload); n != 2 {
		t.Fatalf("added=%d want 2", n)
	}
	if !r.allowTopic("zigbee2mqtt/simon/GGI_SW_OUT_TEST_02") {
		t.Fatal("TEST_02 should be allowed")
	}
	if r.allowTopic("zigbee2mqtt/simon/0xbbbbbbbbbbbbbbbb") {
		t.Fatal("SIMON must be ignored")
	}
	ieee := r.ieeeForTopic("zigbee2mqtt/simon/GGI_SW_OUT_TEST_02")
	if ieee != "0xaaaaaaaaaaaaaaaa" {
		t.Fatalf("ieee=%s", ieee)
	}
	if authSetTopic("zigbee2mqtt/simon/GGI_SW_OUT_TEST_02") != "zigbee2mqtt/simon/GGI_SW_OUT_TEST_02/set" {
		t.Fatal("set topic mismatch")
	}
}
