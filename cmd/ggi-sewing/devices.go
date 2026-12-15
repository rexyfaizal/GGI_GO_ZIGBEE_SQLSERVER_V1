package main

import (
	"encoding/json"
	"log/slog"
	"strings"
	"sync"

	"ggi.local/sewing-zigbee-sql/internal/snapshot"
)

// sewingDevice = satu alat GGI sewing yang dikenal dari Z2M bridge/devices atau seed .env.
type sewingDevice struct {
	IEEE         string
	FriendlyName string
	Model        string
}

type deviceRegistry struct {
	mu      sync.RWMutex
	models  map[string]bool
	aliases map[string]bool
	byIEEE  map[string]sewingDevice
	byName  map[string]sewingDevice // friendly name, ieee mentah, dan "group/name"
}

func newDeviceRegistry(models []string, aliases map[string]bool) *deviceRegistry {
	r := &deviceRegistry{
		models:  map[string]bool{},
		aliases: map[string]bool{},
		byIEEE:  map[string]sewingDevice{},
		byName:  map[string]sewingDevice{},
	}
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m != "" {
			r.models[m] = true
		}
	}
	for k, v := range aliases {
		if v && strings.TrimSpace(k) != "" {
			r.aliases[strings.TrimSpace(k)] = true
		}
	}
	return r
}

func (r *deviceRegistry) seed(ieee, friendly, model string) {
	ieee = strings.TrimSpace(ieee)
	friendly = strings.TrimSpace(friendly)
	if ieee == "" && friendly == "" {
		return
	}
	if model == "" {
		for m := range r.models {
			model = m
			break
		}
	}
	norm := ieee
	if ieee != "" {
		if n, err := snapshot.NormalizeIEEE(ieee); err == nil {
			norm = n
		}
	}
	r.register(sewingDevice{IEEE: norm, FriendlyName: friendly, Model: model})
}

func (r *deviceRegistry) register(d sewingDevice) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.registerLocked(d)
}

func (r *deviceRegistry) registerLocked(d sewingDevice) {
	if d.IEEE != "" {
		r.byIEEE[d.IEEE] = d
		r.byName[d.IEEE] = d
		r.byName[strings.TrimPrefix(d.IEEE, "0x")] = d
	}
	if d.FriendlyName != "" {
		r.byName[d.FriendlyName] = d
		// Z2M group: topic zigbee2mqtt/simon/<name>
		if !strings.Contains(d.FriendlyName, "/") {
			r.byName["simon/"+d.FriendlyName] = d
		}
	}
}

type z2mDevice struct {
	IEEEAddress  string `json:"ieee_address"`
	FriendlyName string `json:"friendly_name"`
	ModelID      string `json:"model_id"`
	Type         string `json:"type"`
}

// updateFromBridge membaca retained/live zigbee2mqtt/.../bridge/devices.
func (r *deviceRegistry) updateFromBridge(payload []byte) int {
	var list []z2mDevice
	if err := json.Unmarshal(payload, &list); err != nil {
		slog.Warn("bridge/devices JSON invalid", "error", err)
		return 0
	}
	added := 0
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, raw := range list {
		if strings.EqualFold(raw.Type, "Coordinator") {
			continue
		}
		model := strings.TrimSpace(raw.ModelID)
		if !r.models[model] {
			continue
		}
		ieee := strings.TrimSpace(raw.IEEEAddress)
		if ieee != "" {
			if n, err := snapshot.NormalizeIEEE(ieee); err == nil {
				ieee = n
			}
		}
		name := strings.TrimSpace(raw.FriendlyName)
		_, existed := r.byIEEE[ieee]
		r.registerLocked(sewingDevice{IEEE: ieee, FriendlyName: name, Model: model})
		if !existed && ieee != "" {
			added++
			slog.Info("sewing device registered", "ieee", ieee, "name", name, "model", model)
		}
	}
	return added
}

func topicTail(topic string) string {
	parts := strings.Split(strings.Trim(topic, "/"), "/")
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

func topicRest(topic string) string {
	return strings.TrimPrefix(topic, "zigbee2mqtt/")
}

func (r *deviceRegistry) lookup(topic string) (sewingDevice, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	name := topicTail(topic)
	rest := topicRest(topic)
	if d, ok := r.byName[name]; ok {
		return d, true
	}
	if d, ok := r.byName[rest]; ok {
		return d, true
	}
	if ieee, err := snapshot.NormalizeIEEE(name); err == nil {
		if d, ok := r.byIEEE[ieee]; ok {
			return d, true
		}
	}
	return sewingDevice{}, false
}

func isWifiTopic(topic string) bool {
	if !strings.HasPrefix(topic, "zigbee2mqtt/wifi/") {
		return false
	}
	tail := topicTail(topic)
	return tail != "" && tail != "set" && tail != "get" && tail != "availability"
}

func (r *deviceRegistry) allowTopic(topic string) bool {
	if isWifiTopic(topic) {
		return true
	}
	if _, ok := r.lookup(topic); ok {
		return true
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	name := topicTail(topic)
	rest := topicRest(topic)
	return r.aliases[name] || r.aliases[rest]
}

func (r *deviceRegistry) ieeeForTopic(topic string) string {
	if isWifiTopic(topic) {
		id := topicTail(topic)
		if len(id) > 24 {
			id = id[:24]
		}
		return id
	}
	if d, ok := r.lookup(topic); ok && d.IEEE != "" {
		return d.IEEE
	}
	name := topicTail(topic)
	if ieee, err := snapshot.NormalizeIEEE(name); err == nil {
		return ieee
	}
	return ""
}

func (r *deviceRegistry) trackKey(topic string) string {
	if ieee := r.ieeeForTopic(topic); ieee != "" {
		return ieee
	}
	return topic
}

func (r *deviceRegistry) list() []sewingDevice {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]sewingDevice, 0, len(r.byIEEE))
	seen := map[string]bool{}
	for ieee, d := range r.byIEEE {
		if seen[ieee] {
			continue
		}
		seen[ieee] = true
		out = append(out, d)
	}
	return out
}

func (r *deviceRegistry) count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byIEEE)
}
