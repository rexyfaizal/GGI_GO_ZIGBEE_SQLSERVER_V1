package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const want = "0x10bda3fffea01728"

func loadEnv() map[string]string {
	m := map[string]string{}
	f, err := os.Open("../.env")
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok {
			m[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return m
}

func main() {
	env := loadEnv()
	broker := env["MQTT_BROKER"]
	if broker == "" {
		broker = "tcp://10.5.2.222:1883"
	}
	opts := mqtt.NewClientOptions().AddBroker(broker).SetClientID(fmt.Sprintf("ggi-probe-%d", time.Now().Unix()))
	opts.SetUsername(env["MQTT_USERNAME"])
	opts.SetPassword(env["MQTT_PASSWORD"])
	c := mqtt.NewClient(opts)
	if t := c.Connect(); t.WaitTimeout(10*time.Second) && t.Error() != nil {
		fmt.Println("connect:", t.Error())
		return
	}
	c.Subscribe("zigbee2mqtt/#", 0, func(_ mqtt.Client, m mqtt.Message) {
		topic := m.Topic()
		p := string(m.Payload())
		switch {
		case strings.HasSuffix(topic, "/bridge/info"):
			var info map[string]any
			_ = json.Unmarshal(m.Payload(), &info)
			fmt.Printf("INFO %s permit_join=%v pan_id=%v channel=%v ext_pan=%v\n",
				topic, info["permit_join"], info["pan_id"], info["channel"], info["extended_pan_id"])
		case strings.HasSuffix(topic, "/bridge/devices"):
			var devs []map[string]any
			_ = json.Unmarshal(m.Payload(), &devs)
			fmt.Printf("DEVICES %s count=%d\n", topic, len(devs))
			found := false
			for _, d := range devs {
				ieee := fmt.Sprint(d["ieee_address"])
				model := fmt.Sprint(d["model_id"])
				fn := fmt.Sprint(d["friendly_name"])
				if ieee == want || model == "GGI_SEWING_OUTPUT_C6" || strings.Contains(fn, "GGI_SW") {
					fmt.Printf("  MATCH ieee=%s name=%s model=%s interview=%v\n", ieee, fn, model, d["interview_completed"])
					if ieee == want {
						found = true
					}
				}
			}
			if !found {
				fmt.Printf("  (IEEE %s TIDAK ada di list ini)\n", want)
			}
		case strings.Contains(topic, want) || strings.Contains(p, want):
			fmt.Printf("MSG %s %s\n", topic, truncate(p, 200))
		}
	})
	time.Sleep(12 * time.Second)
	c.Disconnect(200)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
