/*
  GGI SMART SEWING RFID OUTPUT — WiFi + MQTT Direct (tanpa Zigbee)
  XIAO ESP32-C6 + OLED 2.42" SSD1309 128x64 (SPI) + RFID RDM6300 + button + buzzer

  OLED : CS=D2(GPIO2) DC=D1(GPIO1) RES=D0(GPIO0) SDA/MOSI=D10(GPIO18) SCLK=D8(GPIO19)
  RFID : RX=D7(GPIO17) | Buzzer=D3(GPIO21) | Output Btn=D4(GPIO22) | Switch Proc=D6(GPIO16)

  MQTT Topic:
    Publish   : zigbee2mqtt/wifi/<DEVICE_ID>
    Subscribe : zigbee2mqtt/wifi/<DEVICE_ID>/set

  Tools > Board: XIAO_ESP32C6 (Zigbee Mode: Disabled / Default)
*/
#include <Arduino.h>
#include <math.h>
#include <SPI.h>
#include <WiFi.h>
#include <PubSubClient.h>
#include <ArduinoJson.h>
#include <U8g2lib.h>
#include <Preferences.h>

// ---- Konfigurasi WiFi & MQTT ----
static const char* WIFI_SSID = "Robot_Resource (Lokal)";
static const char* WIFI_PASS = "robot@9876";
static const char* MQTT_HOST = "10.5.0.107";
static constexpr uint16_t MQTT_PORT = 1883;

// ---- Konfigurasi Pin Hardware (sama dengan OLED 7-pin) ----
static constexpr uint8_t PIN_OLED_RST = 0, PIN_OLED_DC = 1, PIN_OLED_CS = 2;
static constexpr uint8_t PIN_OLED_SCK = 19, PIN_OLED_MOSI = 18;
static constexpr uint8_t OLED_CONTRAST = 200;
static constexpr uint8_t PIN_RFID_RX = 17, PIN_BUZZER = 21, PIN_BUTTON = 22, PIN_BTN_PROC = 16;
static constexpr bool USE_EXTERNAL_ANTENNA = true;
static constexpr bool BOOT_BEEP = false;

static constexpr uint32_t BUTTON_DEBOUNCE_MS = 35;
static constexpr uint32_t RFID_REMOVED_GAP_MS = 1200;
static constexpr uint32_t REPORT_RETRY_MS = 3000;
static constexpr uint32_t REPORT_COALESCE_MS = 200;
static constexpr uint32_t PERIODIC_SNAPSHOT_MS = 30000;
static constexpr uint32_t AUTH_TIMEOUT_MS = 10000;
static constexpr uint32_t LOGIN_HOLD_MS = 3000;
static constexpr uint32_t WIFI_RETRY_MS = 10000;
static constexpr uint32_t MQTT_RETRY_MS = 10000;

U8G2_SSD1309_128X64_NONAME0_F_4W_HW_SPI oled(U8G2_R0, PIN_OLED_CS, PIN_OLED_DC, PIN_OLED_RST);
HardwareSerial reader(1);
Preferences prefs;
WiFiClient wifiClient;
PubSubClient mqtt(wifiClient);

String deviceId = "", deviceShortId = "";
String topicPub = "", topicSub = "";

uint32_t lifetimeTotal = 0, syncedLifetime = 0, sessionTotal = 0;
bool logged = false;
bool authPending = false;
uint32_t authStartedAt = 0;
uint32_t loginHoldUntil = 0;
String card = "", pendingCard = "";
String operatorNik = "", operatorName = "", processName = "", woNumber = "-";
String identityLine = "";
static constexpr uint8_t MAX_PROCS = 8;
String procIds[MAX_PROCS], procNames[MAX_PROCS];
uint32_t procTotals[MAX_PROCS] = {0};
float procTargets[MAX_PROCS] = {0};
uint32_t pendingOffline[MAX_PROCS] = {0};
uint8_t procCount = 0, activeProcIdx = 0;
bool pendingLogout = false;
String pendingLogoutCard = "";
bool needOfflineFlush = false;

bool lastWifiOk = false, lastMqttOk = false, snapshotDirty = true;
uint32_t snapshotDirtySince = 0, lastSnapshotAttempt = 0;
uint32_t lastWifiAttempt = 0, lastMqttAttempt = 0;
uint32_t authSeq = 1;

uint32_t beepUntil = 0; bool beeping = false;
bool lastButtonSample = HIGH, stableButton = HIGH;
uint32_t buttonChangeAt = 0;
bool lastProcBtnSample = HIGH, stableProcBtn = HIGH;
uint32_t procBtnChangeAt = 0;

char frame[13] = {0}; uint8_t frameLen = 0; bool inFrame = false;
uint32_t lastFrameAt = 0; bool cardArmed = true;
uint32_t scrollAt = 0;
uint16_t scrollPos = 0;
uint32_t prsScrollAt = 0;
uint16_t prsScrollPos = 0;

enum UiMode : uint8_t { UI_IDLE = 0, UI_WAITING = 1, UI_ACTIVE = 2, UI_DENIED = 3 };
UiMode uiMode = UI_IDLE;
UiMode lastDrawnMode = (UiMode)255;
bool lastDrawnConnected = false;
uint32_t deniedUntil = 0;

static constexpr int OLED_W = 128;
// Baris atas hanya NAMA operator (6px x 15 = 90px) agar tidak tertimpa ikon WiFi+MQTT di kanan
static constexpr uint8_t NAME_CHARS = 15;
// Baris PRS: font 5x7 ≈ 25 char; prefix "PRS: 1/3 " ≈ 9 → sisa ~16 untuk nama
static constexpr uint8_t PRS_NAME_CHARS = 16;

String shorten(String value, size_t n) { return value.length() > n ? value.substring(0, n) : value; }
bool isOnline() { return WiFi.status() == WL_CONNECTED && mqtt.connected(); }
void beep(uint16_t durationMs) { digitalWrite(PIN_BUZZER, HIGH); beeping = true; beepUntil = millis() + durationMs; }
void tickBuzzer() { if (beeping && (int32_t)(millis() - beepUntil) >= 0) { digitalWrite(PIN_BUZZER, LOW); beeping = false; } }
void markDirty() { snapshotDirty = true; snapshotDirtySince = millis(); }

void loadDeviceId() {
  String mac = WiFi.macAddress(); // XX:XX:XX:XX:XX:XX
  mac.replace(":", "");
  if (mac.length() >= 4) {
    deviceShortId = mac.substring(mac.length() - 4);
  } else {
    deviceShortId = "WIFI";
  }
  deviceId = "GGI_WIFI_" + deviceShortId;
  topicPub = "zigbee2mqtt/wifi/" + deviceId;
  topicSub = topicPub + "/set";
}

void drawCentered(const char* text, int y, const uint8_t* font) {
  oled.setFont(font);
  int x = (OLED_W - (int)oled.getStrWidth(text)) / 2;
  oled.drawStr(x < 0 ? 0 : x, y, text);
}
void drawCentered(const String& text, int y, const uint8_t* font) { drawCentered(text.c_str(), y, font); }

void drawInverted(const char* text, int x, int y, const uint8_t* font) {
  oled.setFont(font);
  int w = oled.getStrWidth(text);
  int h = oled.getMaxCharHeight();
  oled.drawBox(x - 2, y - 1, w + 4, h + 1);
  oled.setDrawColor(0);
  oled.drawStr(x, y, text);
  oled.setDrawColor(1);
}
void drawInvertedCentered(const char* text, int y, const uint8_t* font) {
  oled.setFont(font);
  drawInverted(text, (OLED_W - (int)oled.getStrWidth(text)) / 2, y, font);
}

void rebuildIdentityLine() {
  identityLine = operatorName; // NIK sudah tampil di kolom kiri (NIK:)
  scrollPos = 0;
  scrollAt = 0;
}

void resetPrsScroll() {
  prsScrollPos = 0;
  prsScrollAt = 0;
}

String marqueeWindow(const String& full, uint16_t pos, uint8_t maxChars) {
  if (full.length() <= maxChars) return full;
  const String loopStr = full + "   ";
  const uint16_t start = pos % loopStr.length();
  String doubled = loopStr + loopStr;
  return doubled.substring(start, start + maxChars);
}

String identityWindow() {
  return marqueeWindow(identityLine, scrollPos, NAME_CHARS);
}

uint8_t prsNameBudget() {
  return (procCount > 1) ? PRS_NAME_CHARS : (uint8_t)(PRS_NAME_CHARS + 4);
}

String processWindow() {
  return marqueeWindow(processName, prsScrollPos, prsNameBudget());
}

void parseProcesses(const String& raw) {
  procCount = 0;
  activeProcIdx = 0;
  woNumber = "-";
  memset(procTargets, 0, sizeof(procTargets));
  resetPrsScroll();
  int start = 0;
  while (start <= (int)raw.length() && procCount < MAX_PROCS) {
    int sep = raw.indexOf('|', start);
    String part = (sep < 0) ? raw.substring(start) : raw.substring(start, sep);
    part.trim();
    if (part.length()) {
      int colon = part.indexOf(':');
      String pid = "", pname = part;
      if (colon > 0) {
        pid = part.substring(0, colon);
        pname = part.substring(colon + 1);
      }
      pname.trim();
      if (pname.startsWith("WO ")) {
        String rest = pname.substring(3);
        rest.trim();
        int sp = rest.indexOf(' ');
        if (sp > 0) {
          woNumber = rest.substring(0, sp);
          pname = rest.substring(sp + 1);
          pname.trim();
        } else if (rest.length()) {
          woNumber = rest;
          pname = "-";
        }
      }
      procIds[procCount] = pid;
      procNames[procCount] = pname;
      procCount++;
    }
    if (sep < 0) break;
    start = sep + 1;
  }
  if (procCount > 0) processName = procNames[0];
}

// Override proses dari JSON array penuh (WiFi): [{id,name}, ...]
void applyProcList(JsonArray arr, const String& wo) {
  if (arr.size() == 0) return;
  procCount = 0;
  activeProcIdx = 0;
  resetPrsScroll();
  if (wo.length()) woNumber = wo;
  for (JsonVariant v : arr) {
    if (procCount >= MAX_PROCS) break;
    if (!v.is<JsonObject>()) continue;
    JsonObject o = v.as<JsonObject>();
    long id = o["id"] | 0L;
    String pname = o["name"] | "";
    pname.trim();
    if (id <= 0 && pname.length() == 0) continue;
    procIds[procCount] = (id > 0) ? String(id) : "";
    procNames[procCount] = pname.length() ? pname : "-";
    procCount++;
  }
  if (procCount > 0) processName = procNames[0];
}

void applyIdentity(const String& nik, const String& nama, const String& proses) {
  if (nik.length()) operatorNik = nik;
  if (nama.length()) operatorName = nama;
  if (proses.length()) parseProcesses(proses);
  if (operatorName.length() == 0) operatorName = "OPERATOR";
  if (operatorNik.length() == 0 || operatorNik == "0") operatorNik = "-";
  if (processName.length() == 0) processName = "-";
  rebuildIdentityLine();
}

void drawActive();

void tickIdentityScroll() {
  if (uiMode != UI_ACTIVE) return;
  bool needRedraw = false;
  if (identityLine.length() > NAME_CHARS) {
    if ((int32_t)(millis() - scrollAt) >= 300) {
      scrollAt = millis();
      scrollPos++;
      needRedraw = true;
    }
  }
  if (processName.length() > prsNameBudget()) {
    if ((int32_t)(millis() - prsScrollAt) >= 300) {
      prsScrollAt = millis();
      prsScrollPos++;
      needRedraw = true;
    }
  }
  if (needRedraw) drawActive();
}

// Ikon status jaringan tanpa huruf (lebar 19px, tinggi 7px):
// Kiri: 3 bar sinyal (WiFi OK) atau tanda silang (WiFi putus)
// Kanan: dot penuh (MQTT OK) atau lingkaran kosong (MQTT putus)
void drawNetIcons(int x, int y) {
  const bool wifiOk = (WiFi.status() == WL_CONNECTED);
  const bool mqttOk = wifiOk && mqtt.connected();
  if (wifiOk) {
    oled.drawBox(x + 0, y + 5, 2, 2);
    oled.drawBox(x + 3, y + 3, 2, 4);
    oled.drawBox(x + 6, y + 1, 2, 6);
  } else {
    oled.drawLine(x + 1, y + 1, x + 6, y + 6);
    oled.drawLine(x + 6, y + 1, x + 1, y + 6);
  }
  if (mqttOk) {
    oled.drawDisc(x + 15, y + 3, 3);
  } else {
    oled.drawCircle(x + 15, y + 3, 3);
  }
}

void drawIdle() {
  oled.clearBuffer();
  oled.setFont(u8g2_font_6x10_tf);
  oled.drawStr(0, 0, "RFID");
  drawNetIcons(OLED_W - 20, 1);
  oled.drawHLine(0, 11, OLED_W);
  drawCentered("Tap Your Card", 22, u8g2_font_helvB12_tf);
  oled.setFont(u8g2_font_5x7_tf);
  oled.drawStr(0, 56, "WIFI MQTT");
  const String id = String("ID ") + deviceShortId;
  oled.drawStr(OLED_W - oled.getStrWidth(id.c_str()), 56, id.c_str());
  oled.sendBuffer();
}

void drawWaiting() {
  oled.clearBuffer();
  drawCentered("CEK KARTU...", 4, u8g2_font_7x14B_tf);
  drawCentered(String("RFID ") + shorten(pendingCard, 10), 26, u8g2_font_6x10_tf);
  if (isOnline()) drawCentered("Menunggu server", 46, u8g2_font_6x10_tf);
  else drawInvertedCentered("MQTT OFF", 46, u8g2_font_6x10_tf);
  oled.sendBuffer();
}

void drawDenied() {
  oled.clearBuffer();
  drawInvertedCentered("DITOLAK", 4, u8g2_font_helvB14_tf);
  drawCentered("Kartu tidak terdaftar", 34, u8g2_font_6x10_tf);
  drawCentered("di dbo.employee", 46, u8g2_font_6x10_tf);
  oled.sendBuffer();
}

void drawActive() {
  oled.clearBuffer();
  // Atas kiri: nama operator (marquee bila panjang), atas kanan: ikon WiFi + MQTT
  oled.setFont(u8g2_font_6x10_tf);
  oled.drawStr(0, 0, identityWindow().c_str());
  drawNetIcons(OLED_W - 20, 1);
  oled.drawHLine(0, 10, OLED_W);

  // Kiri: NIK, WO, Target
  oled.setFont(u8g2_font_5x7_tf);
  oled.drawStr(0, 14, (String("NIK:") + shorten(operatorNik, 9)).c_str());
  oled.drawStr(0, 24, (String("WO :") + shorten(woNumber, 9)).c_str());
  String tgtLine = "TGT:-/j";
  if (procCount > 0 && activeProcIdx < procCount && procTargets[activeProcIdx] > 0.05f) {
    char buf[16];
    float t = procTargets[activeProcIdx];
    if (fabsf(t - roundf(t)) < 0.05f) snprintf(buf, sizeof(buf), "TGT:%.0f/j", t);
    else snprintf(buf, sizeof(buf), "TGT:%.1f/j", t);
    tgtLine = buf;
  }
  oled.drawStr(0, 44, tgtLine.c_str());

  // Kanan: kotak OUTPUT besar per proses aktif
  const int bx = 66, by = 13, bw = 62, bh = 38;
  oled.drawRFrame(bx, by, bw, bh, 3);
  oled.setFont(u8g2_font_5x7_tf);
  const int lblW = oled.getStrWidth("OUTPUT");
  oled.drawStr(bx + (bw - lblW) / 2, by + 2, "OUTPUT");

  uint32_t shownOut = (procCount > 0 && activeProcIdx < procCount) ? procTotals[activeProcIdx] : sessionTotal;
  String outStr = String(shownOut);
  oled.setFont(outStr.length() <= 3 ? u8g2_font_logisoso20_tn : u8g2_font_logisoso16_tn);
  const int numW = oled.getStrWidth(outStr.c_str());
  oled.drawStr(bx + (bw - numW) / 2, by + 13, outStr.c_str());

  // Bawah: PRS: <nama proses> (marquee bila panjang)
  oled.drawHLine(0, 53, OLED_W);
  oled.setFont(u8g2_font_5x7_tf);
  String prsLine = "PRS: ";
  if (procCount > 1) {
    prsLine += String(activeProcIdx + 1) + "/" + String(procCount) + " ";
  }
  prsLine += processWindow();
  oled.drawStr(0, 56, prsLine.c_str());
  oled.sendBuffer();
}

void refreshScreen(bool force = false) {
  const bool online = isOnline();
  if (!force && uiMode == lastDrawnMode && online == lastDrawnConnected) return;
  lastDrawnMode = uiMode;
  lastDrawnConnected = online;
  if (uiMode == UI_WAITING) drawWaiting();
  else if (uiMode == UI_DENIED) drawDenied();
  else if (uiMode == UI_ACTIVE) drawActive();
  else drawIdle();
}

int nibble(char c) {
  if (c >= '0' && c <= '9') return c - '0';
  if (c >= 'A' && c <= 'F') return c - 'A' + 10;
  if (c >= 'a' && c <= 'f') return c - 'a' + 10;
  return -1;
}

bool decodeRFID(const char* source, char* out) {
  uint8_t x = 0;
  for (int i = 0; i < 12; i++) if (nibble(source[i]) < 0) return false;
  for (int i = 0; i < 10; i += 2) x ^= (uint8_t)((nibble(source[i]) << 4) | nibble(source[i + 1]));
  const uint8_t got = (uint8_t)((nibble(source[10]) << 4) | nibble(source[11]));
  if (x != got) return false;
  char hexId[9]; memcpy(hexId, source + 2, 8); hexId[8] = 0;
  uint32_t id = strtoul(hexId, nullptr, 16);
  snprintf(out, 11, "%010lu", (unsigned long)id);
  return true;
}

void clearSession() {
  logged = false; authPending = false; card = ""; pendingCard = ""; sessionTotal = 0;
  operatorNik = ""; operatorName = ""; processName = ""; woNumber = "-"; identityLine = "";
  procCount = 0; activeProcIdx = 0;
  memset(procTotals, 0, sizeof(procTotals));
  memset(procTargets, 0, sizeof(procTargets));
  scrollPos = 0;
  resetPrsScroll();
  uiMode = UI_IDLE; authStartedAt = 0; loginHoldUntil = 0;
}

bool publishAuthEventWithTotal(uint8_t action, const String& rfidOrProcId, uint32_t totalVal) {
  if (!isOnline()) return false;
  JsonDocument doc;
  doc["auth_event"] = (uint64_t)millis() + (uint64_t)(++authSeq) * 100000ULL;
  doc["auth_action"] = action;
  doc["rfid_user"] = rfidOrProcId;
  doc["output_total"] = totalVal;
  char buf[256];
  size_t n = serializeJson(doc, buf, sizeof(buf));
  bool ok = mqtt.publish(topicPub.c_str(), buf, n);
  Serial.printf("[MQTT PUB] action=%u total=%lu payload=%s ok=%d\n", action, (unsigned long)totalVal, buf, ok ? 1 : 0);
  return ok;
}

bool publishAuthEvent(uint8_t action, const String& rfidOrProcId) {
  return publishAuthEventWithTotal(action, rfidOrProcId, lifetimeTotal);
}

bool publishOutputSnapshotVal(uint32_t totalVal) {
  if (!isOnline()) return false;
  JsonDocument doc;
  doc["output_total"] = totalVal;
  char buf[96];
  size_t n = serializeJson(doc, buf, sizeof(buf));
  bool ok = mqtt.publish(topicPub.c_str(), buf, n);
  Serial.printf("[MQTT SNAPSHOT] total=%lu login=%u sent=%s\n",
    (unsigned long)totalVal, logged ? 1 : 0, ok ? "OK" : "FAIL");
  return ok;
}

bool publishOutputSnapshot() {
  bool ok = publishOutputSnapshotVal(lifetimeTotal);
  if (ok) syncedLifetime = lifetimeTotal;
  return ok;
}

void flushOfflineQueue() {
  if (!isOnline()) return;
  bool anyPending = false;
  for (uint8_t i = 0; i < MAX_PROCS; ++i) {
    if (pendingOffline[i] > 0) {
      anyPending = true;
      if (i < procCount && procIds[i].length()) {
        publishAuthEventWithTotal(2, procIds[i], syncedLifetime);
        mqtt.loop();
        delay(150);
      }
      uint32_t nextTotal = syncedLifetime + pendingOffline[i];
      if (nextTotal > lifetimeTotal) nextTotal = lifetimeTotal;
      if (publishOutputSnapshotVal(nextTotal)) {
        syncedLifetime = nextTotal;
        pendingOffline[i] = 0;
        mqtt.loop();
        delay(150);
      } else {
        return; // coba lagi nanti
      }
    }
  }
  if (anyPending && logged && procCount > 1 && activeProcIdx < procCount && procIds[activeProcIdx].length()) {
    publishAuthEventWithTotal(2, procIds[activeProcIdx], syncedLifetime);
    mqtt.loop();
  }
  if (pendingLogout) {
    if (publishAuthEventWithTotal(0, pendingLogoutCard, syncedLifetime)) {
      pendingLogout = false;
      pendingLogoutCard = "";
    }
  }
  needOfflineFlush = false;
}

void onMqttMessage(char* topic, byte* payload, unsigned int length) {
  JsonDocument doc;
  DeserializationError err = deserializeJson(doc, payload, length);
  if (err) {
    Serial.printf("[MQTT] JSON error: %s\n", err.c_str());
    return;
  }

  String nik = doc["nik"] | "";
  String nama = doc["operator_name"] | "";
  String proses = doc["process_name"] | "";
  String woFromServer = doc["wo_no"] | "";
  int status = doc["login_status"] | -1;

  if (nik.length() || nama.length() || proses.length()) {
    applyIdentity(nik, nama, proses);
  }
  // WiFi: proc_list menimpa process_name yang terpotong (batas Zigbee lama)
  if (doc["proc_list"].is<JsonArray>()) {
    applyProcList(doc["proc_list"].as<JsonArray>(), woFromServer);
    if (processName.length() == 0) processName = "-";
  } else if (woFromServer.length()) {
    woNumber = woFromServer;
  }

  if (status < 0) {
    if (logged && uiMode == UI_ACTIVE) refreshScreen(true);
    return;
  }

  Serial.printf("[AUTH] loginStatus=%d pending=%d rfid=%s\n", status, authPending ? 1 : 0, pendingCard.c_str());
  if (!authPending) {
    if (status == 0 && logged) {
      if ((int32_t)(millis() - loginHoldUntil) < 0) return;
      Serial.println("[AUTH] server forced logout");
      clearSession();
      markDirty();
      refreshScreen(true);
    }
    return;
  }

  if (status == 1) {
    logged = true;
    card = pendingCard;
    authPending = false;
    sessionTotal = 0;
    memset(procTotals, 0, sizeof(procTotals));
    memset(procTargets, 0, sizeof(procTargets));
    if (doc["proc_outputs"].is<JsonArray>()) {
      JsonArray arr = doc["proc_outputs"].as<JsonArray>();
      uint8_t idx = 0;
      for (JsonVariant v : arr) {
        if (idx >= MAX_PROCS) break;
        uint32_t val = v.as<uint32_t>();
        procTotals[idx++] = val;
        sessionTotal += val;
      }
    }
    if (doc["proc_targets"].is<JsonArray>()) {
      JsonArray arr = doc["proc_targets"].as<JsonArray>();
      uint8_t idx = 0;
      for (JsonVariant v : arr) {
        if (idx >= MAX_PROCS) break;
        procTargets[idx++] = v.as<float>();
      }
    }
    loginHoldUntil = millis() + LOGIN_HOLD_MS;
    cardArmed = false;
    lastFrameAt = millis();
    if (operatorName.length() == 0) {
      operatorName = "...";
      operatorNik = "-";
      processName = "-";
      rebuildIdentityLine();
    }
    uiMode = UI_ACTIVE;
    beep(65);
    markDirty();
    refreshScreen(true);
    Serial.printf("[LOGIN] ALLOW RFID=%s NIK=%s NAMA=%s PROCS=%u PRS=%s\n",
      card.c_str(), operatorNik.c_str(), operatorName.c_str(),
      (unsigned)procCount, processName.c_str());
    return;
  }

  // status == 0 -> DENY
  authPending = false;
  String denied = pendingCard;
  pendingCard = "";
  uiMode = UI_DENIED;
  deniedUntil = millis() + 2000;
  beep(170);
  markDirty();
  refreshScreen(true);
  Serial.printf("[LOGIN] DENY RFID=%s\n", denied.c_str());
}

void beginAuthRequest(const String& newCard) {
  pendingCard = newCard;
  authPending = true;
  authStartedAt = millis();
  logged = false;
  sessionTotal = 0;
  card = "";
  operatorNik = ""; operatorName = ""; processName = ""; woNumber = "-"; identityLine = "";
  procCount = 0; activeProcIdx = 0;
  memset(procTotals, 0, sizeof(procTotals));
  memset(procTargets, 0, sizeof(procTargets));
  resetPrsScroll();
  uiMode = UI_WAITING;
  refreshScreen(true);
  Serial.printf("[AUTH] REQUEST RFID=%s\n", pendingCard.c_str());
  publishAuthEvent(1, pendingCard);
}

void setRFID(const String& newCard) {
  if (authPending) {
    Serial.println("[AUTH] IGNORE TAP WHILE WAITING SERVER");
    beep(100);
    return;
  }
  if (!logged) {
    if (!isOnline()) {
      Serial.println("[AUTH] DENIED MQTT OFFLINE");
      beep(170);
      return;
    }
    beginAuthRequest(newCard);
    return;
  }
  if (newCard == card) {
    if ((int32_t)(millis() - loginHoldUntil) < 0) {
      cardArmed = false;
      lastFrameAt = millis();
      return;
    }
    Serial.printf("[LOGOUT] RFID=%s SESSION=%lu\n", card.c_str(), (unsigned long)sessionTotal);
    if (isOnline()) {
      publishAuthEvent(0, card);
    } else {
      pendingLogout = true;
      pendingLogoutCard = card;
      needOfflineFlush = true;
      Serial.println("[LOGOUT] OFFLINE — antre kirim saat reconnect");
    }
    clearSession();
    beep(65);
    markDirty();
    refreshScreen(true);
  } else {
    Serial.println("[AUTH] DIFFERENT CARD: LOGOUT CURRENT FIRST");
    beep(170);
  }
}

void readRfid() {
  while (reader.available()) {
    int b = reader.read();
    if (b == 0x02) { inFrame = true; frameLen = 0; continue; }
    if (!inFrame) continue;
    if (b == 0x03) {
      if (frameLen == 12) {
        char decoded[11];
        if (decodeRFID(frame, decoded)) {
          lastFrameAt = millis();
          if (cardArmed) { cardArmed = false; setRFID(String(decoded)); }
        }
      }
      inFrame = false; frameLen = 0; continue;
    }
    if (frameLen < 12) frame[frameLen++] = (char)b;
    else { inFrame = false; frameLen = 0; }
  }
  if (!cardArmed && millis() - lastFrameAt >= RFID_REMOVED_GAP_MS) cardArmed = true;
}

void tickAuthTimeout() {
  if (!authPending) return;
  if (millis() - authStartedAt < AUTH_TIMEOUT_MS) return;
  Serial.println("[AUTH] TIMEOUT — DENY");
  authPending = false;
  pendingCard = "";
  uiMode = UI_DENIED;
  deniedUntil = millis() + 2000;
  beep(170);
  markDirty();
  refreshScreen(true);
}

void tickDeniedScreen() {
  if (uiMode == UI_DENIED && (int32_t)(millis() - deniedUntil) >= 0) {
    uiMode = UI_IDLE;
    refreshScreen(true);
  }
}

void readButton() {
  bool sample = digitalRead(PIN_BUTTON);
  if (sample != lastButtonSample) buttonChangeAt = millis();
  if (millis() - buttonChangeAt >= BUTTON_DEBOUNCE_MS && sample != stableButton) {
    stableButton = sample;
    if (stableButton == LOW) {
      if (!logged) { Serial.println("[OUTPUT] DENIED NO LOGIN"); beep(170); }
      else if (lifetimeTotal >= 16000000UL) { Serial.println("[OUTPUT] TOTAL LIMIT REACHED"); beep(170); }
      else {
        ++sessionTotal; ++lifetimeTotal;
        if (activeProcIdx < MAX_PROCS) ++procTotals[activeProcIdx];
        prefs.putUInt("life", lifetimeTotal);
        if (isOnline() && !needOfflineFlush) {
          markDirty();
        } else {
          if (activeProcIdx < MAX_PROCS) ++pendingOffline[activeProcIdx];
          needOfflineFlush = true;
          Serial.printf("[OUTPUT OFFLINE] PRS[%u] pending=%lu\n",
            (unsigned)(activeProcIdx + 1),
            (unsigned long)(activeProcIdx < MAX_PROCS ? pendingOffline[activeProcIdx] : 0));
        }
        Serial.printf("[OUTPUT] SESSION=%lu PROC_OUT=%lu LIFETIME=%lu RFID=%s\n",
          (unsigned long)sessionTotal,
          (unsigned long)(activeProcIdx < MAX_PROCS ? procTotals[activeProcIdx] : sessionTotal),
          (unsigned long)lifetimeTotal, card.c_str());
        beep(45); drawActive();
      }
    }
  }
  lastButtonSample = sample;
}

void readProcButton() {
  bool sample = digitalRead(PIN_BTN_PROC);
  if (sample != lastProcBtnSample) procBtnChangeAt = millis();
  if (millis() - procBtnChangeAt >= BUTTON_DEBOUNCE_MS && sample != stableProcBtn) {
    stableProcBtn = sample;
    if (stableProcBtn == LOW) {
      if (!logged || procCount <= 1) {
        beep(120);
      } else {
        activeProcIdx = (activeProcIdx + 1) % procCount;
        processName = procNames[activeProcIdx];
        resetPrsScroll();
        Serial.printf("[PROC] SWITCH %u/%u id=%s name=%s\n",
          (unsigned)(activeProcIdx + 1), (unsigned)procCount,
          procIds[activeProcIdx].c_str(), processName.c_str());
        if (isOnline() && procIds[activeProcIdx].length()) {
          publishAuthEvent(2, procIds[activeProcIdx]);
        }
        beep(35);
        drawActive();
      }
    }
  }
  lastProcBtnSample = sample;
}

void sendSnapshot() {
  if (!snapshotDirty || !isOnline()) return;
  uint32_t now = millis();
  if (now - snapshotDirtySince < REPORT_COALESCE_MS || now - lastSnapshotAttempt < REPORT_RETRY_MS) return;
  lastSnapshotAttempt = now;
  snapshotDirty = !publishOutputSnapshot();
}

void tickNetwork() {
  uint32_t now = millis();
  if (WiFi.status() != WL_CONNECTED) {
    if (now - lastWifiAttempt >= WIFI_RETRY_MS) {
      lastWifiAttempt = now;
      Serial.printf("[WIFI] Connecting to %s...\n", WIFI_SSID);
      WiFi.begin(WIFI_SSID, WIFI_PASS);
    }
    return;
  }
  if (!mqtt.connected()) {
    if (now - lastMqttAttempt >= MQTT_RETRY_MS) {
      Serial.printf("[MQTT] Connecting to %s:%u as %s...\n", MQTT_HOST, MQTT_PORT, deviceId.c_str());
      if (mqtt.connect(deviceId.c_str())) {
        Serial.println("[MQTT] CONNECTED");
        mqtt.subscribe(topicSub.c_str());
        Serial.printf("[MQTT] Subscribed: %s\n", topicSub.c_str());
        if (needOfflineFlush) {
          flushOfflineQueue();
        }
        markDirty();
      } else {
        Serial.printf("[MQTT] FAILED rc=%d\n", mqtt.state());
      }
      lastMqttAttempt = millis(); // catat SETELAH connect selesai agar tidak loop tanpa jeda
    }
  } else {
    mqtt.loop();
  }
}

void setup() {
  pinMode(PIN_BUZZER, OUTPUT); digitalWrite(PIN_BUZZER, LOW);
  pinMode(PIN_BUTTON, INPUT_PULLUP); stableButton = lastButtonSample = digitalRead(PIN_BUTTON);
  pinMode(PIN_BTN_PROC, INPUT_PULLUP); stableProcBtn = lastProcBtnSample = digitalRead(PIN_BTN_PROC);

  Serial.begin(115200); delay(100);
  Serial.println("\nGGI SEWING — WIFI + MQTT DIRECT");
  prefs.begin("ggi_output", false);
  lifetimeTotal = prefs.getUInt("life", 0);
  syncedLifetime = lifetimeTotal;

  // RF Switch XIAO ESP32-C6
  pinMode(3, OUTPUT); digitalWrite(3, LOW); delay(50);
  pinMode(14, OUTPUT); digitalWrite(14, USE_EXTERNAL_ANTENNA ? HIGH : LOW); delay(50);
  Serial.println(USE_EXTERNAL_ANTENNA ? "[RF] EXTERNAL U.FL ANTENNA" : "[RF] INTERNAL CERAMIC ANTENNA");

  SPI.begin(PIN_OLED_SCK, -1, PIN_OLED_MOSI, -1);
  oled.begin();
  oled.setContrast(OLED_CONTRAST);
  oled.setFontPosTop();
  oled.setFontMode(1);
  reader.begin(9600, SERIAL_8N1, PIN_RFID_RX, -1);

  WiFi.mode(WIFI_STA);
  loadDeviceId();
  Serial.printf("[DEVICE] ID=%s PUB=%s SUB=%s\n", deviceId.c_str(), topicPub.c_str(), topicSub.c_str());

  wifiClient.setTimeout(1); // timeout TCP 1 detik agar tidak membekukan tombol saat MQTT down
  mqtt.setServer(MQTT_HOST, MQTT_PORT);
  mqtt.setBufferSize(512);
  mqtt.setCallback(onMqttMessage);

  uiMode = UI_IDLE;
  refreshScreen(true);
  if (BOOT_BEEP) beep(40);
  lastWifiAttempt = millis() - WIFI_RETRY_MS;
  lastMqttAttempt = millis() - MQTT_RETRY_MS;
}

void loop() {
  static uint32_t lastPeriodic = 0;
  tickNetwork();

  const bool wifiOk = (WiFi.status() == WL_CONNECTED);
  const bool mqttOk = wifiOk && mqtt.connected();
  if (wifiOk != lastWifiOk || mqttOk != lastMqttOk) {
    lastWifiOk = wifiOk;
    lastMqttOk = mqttOk;
    Serial.printf("[NET] WIFI=%s MQTT=%s\n", wifiOk ? "OK" : "OFF", mqttOk ? "OK" : "OFF");
    refreshScreen(true);
  }
  if (mqttOk && millis() - lastPeriodic >= PERIODIC_SNAPSHOT_MS) {
    lastPeriodic = millis();
    markDirty();
  }

  readRfid();
  readButton();
  readProcButton();
  tickAuthTimeout();
  tickDeniedScreen();
  tickIdentityScroll();
  tickBuzzer();
  sendSnapshot();
  delay(1);
}
