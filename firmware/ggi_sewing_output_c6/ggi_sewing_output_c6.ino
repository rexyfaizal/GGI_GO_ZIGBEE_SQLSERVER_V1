/*
  GGI SMART SEWING RFID OUTPUT — custom cluster auth (pola SIMON)
  XIAO ESP32-C6 + OLED 2.42" SSD1309 128x64 (SPI) + RFID RDM6300 + button + buzzer

  OLED : CS=D2(GPIO2) DC=D1(GPIO1) RES=D0(GPIO0) SDA/MOSI=D10(GPIO18) SCLK=D8(GPIO19)
  Library: U8g2 (Library Manager -> "U8g2" by oliver)

  EP12 AI : lifetime output total
  EP13    : custom cluster 0xFC10
            CMD 0x01 authRequest "1|RFID" / "0|RFID"
            ATTR nik / loginStatus / operatorName / processName

  Ganti layar saja tidak perlu permit join (endpoint tidak berubah).
*/
#include <Arduino.h>
#include <SPI.h>
#include <U8g2lib.h>
#include <Preferences.h>
#ifndef ZIGBEE_MODE_ED
#error "Select Tools > Zigbee Mode > Zigbee ED (End Device)"
#endif
#include "Zigbee.h"
#include "esp_zigbee_cluster.h"
#include "zcl/esp_zigbee_zcl_command.h"
#include "ZigbeeGGIAuth.h"
#include "esp_mac.h"

static constexpr uint8_t PIN_OLED_RST=0, PIN_OLED_DC=1, PIN_OLED_CS=2;
static constexpr uint8_t PIN_OLED_SCK=19, PIN_OLED_MOSI=18;
static constexpr uint8_t OLED_CONTRAST=200; // 0..255
static constexpr uint8_t PIN_RFID_RX=17, PIN_BUZZER=21, PIN_BUTTON=22, PIN_BTN_PROC=16; // D6 = ganti proses
static constexpr bool USE_EXTERNAL_ZB_ANTENNA=true;
// true sekali setelah ganti endpoint/cluster, lalu kembalikan false
static constexpr bool FORCE_ZB_FACTORY_RESET=false;
static constexpr bool BOOT_BEEP=false;
static constexpr uint32_t BUTTON_DEBOUNCE_MS=35;
static constexpr uint32_t RFID_REMOVED_GAP_MS=1200;
static constexpr uint32_t REPORT_RETRY_MS=3000;
static constexpr uint32_t REPORT_COALESCE_MS=250;
static constexpr uint32_t PERIODIC_SNAPSHOT_MS=30000;
static constexpr uint32_t AUTH_TIMEOUT_MS=12000;
// Cegah tap/bounce kartu yang sama langsung logout setelah ALLOW + ignore loginStatus=0 sisa dari Z2M
static constexpr uint32_t LOGIN_HOLD_MS=3000;

// Layar kosong / bergeser? coba U8G2_SSD1309_128X64_NONAME2_F_4W_HW_SPI.
// Modul ternyata SSD1306? pakai U8G2_SSD1306_128X64_NONAME_F_4W_HW_SPI.
U8G2_SSD1309_128X64_NONAME0_F_4W_HW_SPI oled(U8G2_R0, PIN_OLED_CS, PIN_OLED_DC, PIN_OLED_RST);
HardwareSerial reader(1);
Preferences prefs;
ZigbeeAnalog zbTotal(12);
ZigbeeGGIAuth zbAuth(13);

uint32_t lifetimeTotal=0, sessionTotal=0;
bool logged=false;
bool authPending=false;
uint32_t authStartedAt=0;
uint32_t loginHoldUntil=0;
String card="", pendingCard="";
String operatorNik="", operatorName="", processName="", woNumber="-";
String identityLine="";
static constexpr uint8_t MAX_PROCS=5;
String procIds[MAX_PROCS];
String procNames[MAX_PROCS];
uint32_t procTotals[MAX_PROCS]={0};
uint8_t procCount=0, activeProcIdx=0;
bool lastProcBtnSample=HIGH, stableProcBtn=HIGH;
uint32_t procBtnChangeAt=0;
bool lastConnection=false, snapshotDirty=true;
uint32_t snapshotDirtySince=0, lastSnapshotAttempt=0;
uint32_t beepUntil=0; bool beeping=false;
bool lastButtonSample=HIGH, stableButton=HIGH;
uint32_t buttonChangeAt=0;
char frame[13]={0}; uint8_t frameLen=0; bool inFrame=false;
uint32_t lastFrameAt=0; bool cardArmed=true;
uint32_t scrollAt=0;
uint16_t scrollPos=0; // geser per karakter (font monospace)

enum UiMode : uint8_t { UI_IDLE=0, UI_WAITING=1, UI_ACTIVE=2, UI_DENIED=3 };
UiMode uiMode=UI_IDLE;
UiMode lastDrawnMode=(UiMode)255;
bool lastDrawnJoined=false;
uint32_t deniedUntil=0;
uint32_t lastConnUiAt=0;
volatile bool uiForceRedraw=false;

String shorten(String value, size_t n) { return value.length()>n?value.substring(0,n):value; }

// IEEE Zigbee alat ini (format sama dengan Zigbee2MQTT, mis. 0x10bda3fffe9ebbc4).
String deviceIeee="", deviceShortId="";
void loadDeviceIeee(){
  uint8_t mac[8]={0};
  char buf[19];
  if(esp_read_mac(mac, ESP_MAC_IEEE802154)!=ESP_OK){ deviceIeee="0x????????????????"; deviceShortId="????"; return; }
  snprintf(buf, sizeof(buf), "0x%02x%02x%02x%02x%02x%02x%02x%02x",
    mac[0],mac[1],mac[2],mac[3],mac[4],mac[5],mac[6],mac[7]);
  deviceIeee=buf;
  snprintf(buf, sizeof(buf), "%02X%02X", mac[6], mac[7]);
  deviceShortId=buf;
}
void beep(uint16_t durationMs) { digitalWrite(PIN_BUZZER,HIGH); beeping=true; beepUntil=millis()+durationMs; }
void tickBuzzer() { if(beeping && (int32_t)(millis()-beepUntil)>=0){ digitalWrite(PIN_BUZZER,LOW); beeping=false; } }
void markDirty(){ snapshotDirty=true; snapshotDirtySince=millis(); }

// ---- OLED 128x64 (koordinat y = sisi ATAS teks, setFontPosTop) ----
static constexpr int OLED_W=128;
static constexpr uint8_t SMALL_CHARS=21; // u8g2_font_6x10_tf: 6 px/karakter -> 21 karakter per baris

void drawCentered(const char* text, int y, const uint8_t* font){
  oled.setFont(font);
  int x=(OLED_W-(int)oled.getStrWidth(text))/2;
  oled.drawStr(x<0?0:x, y, text);
}
void drawCentered(const String& text, int y, const uint8_t* font){ drawCentered(text.c_str(), y, font); }

// Teks putih di atas kotak (pengganti warna "peringatan" di layar mono).
void drawInverted(const char* text, int x, int y, const uint8_t* font){
  oled.setFont(font);
  int w=oled.getStrWidth(text);
  int h=oled.getMaxCharHeight();
  oled.drawBox(x-2, y-1, w+4, h+1);
  oled.setDrawColor(0);
  oled.drawStr(x, y, text);
  oled.setDrawColor(1);
}
void drawInvertedCentered(const char* text, int y, const uint8_t* font){
  oled.setFont(font);
  drawInverted(text, (OLED_W-(int)oled.getStrWidth(text))/2, y, font);
}

void rebuildIdentityLine(){
  identityLine = operatorName + " / " + operatorNik;
  scrollPos = 0;
  scrollAt = 0;
}

// Baris identitas: kalau lebih dari 21 karakter, digeser per karakter (marquee).
String identityWindow(){
  if(identityLine.length() <= SMALL_CHARS) return identityLine;
  const String loop = identityLine + "   ";
  const uint16_t start = scrollPos % loop.length();
  String doubled = loop + loop;
  return doubled.substring(start, start + SMALL_CHARS);
}

void drawActive();

// Format dari server: "id1:WO 189012 Nama1|id2:WO 189012 Nama2" (atau teks biasa).
void parseProcesses(const String &raw){
  procCount = 0;
  activeProcIdx = 0;
  woNumber = "-";
  int start = 0;
  while(start <= raw.length() && procCount < MAX_PROCS){
    int sep = raw.indexOf('|', start);
    String part = (sep < 0) ? raw.substring(start) : raw.substring(start, sep);
    part.trim();
    if(part.length()){
      int colon = part.indexOf(':');
      String pid = "", pname = part;
      if(colon > 0){
        pid = part.substring(0, colon);
        pname = part.substring(colon + 1);
      }
      pname.trim();
      if(pname.startsWith("WO ")){
        String rest = pname.substring(3);
        rest.trim();
        int sp = rest.indexOf(' ');
        if(sp > 0){
          woNumber = rest.substring(0, sp);
          pname = rest.substring(sp + 1);
          pname.trim();
        } else if(rest.length()){
          woNumber = rest;
          pname = "-";
        }
      }
      procIds[procCount] = pid;
      procNames[procCount] = pname;
      procCount++;
    }
    if(sep < 0) break;
    start = sep + 1;
  }
  if(procCount > 0) processName = procNames[0];
}

void applyIdentity(const String &nik, const String &nama, const String &proses){
  if(nik.length()) operatorNik = nik;
  if(nama.length()) operatorName = nama;
  if(proses.length()) parseProcesses(proses);
  if(operatorName.length()==0) operatorName = "OPERATOR";
  if(operatorNik.length()==0 || operatorNik=="0") operatorNik = "-";
  if(processName.length()==0) processName = "-";
  rebuildIdentityLine();
}

void tickIdentityScroll(){
  if(uiMode != UI_ACTIVE) return;
  if(identityLine.length() <= SMALL_CHARS) return;
  if((int32_t)(millis() - scrollAt) < 300) return;
  scrollAt = millis();
  scrollPos++;
  drawActive();
}

void drawIdle(){
  oled.clearBuffer();
  oled.setFont(u8g2_font_6x10_tf);
  oled.drawStr(0, 0, "RFID");
  if(Zigbee.connected()){
    oled.drawStr(OLED_W - oled.getStrWidth("ZB OK"), 0, "ZB OK");
  } else {
    drawInverted("ZB WAIT", OLED_W - 2 - oled.getStrWidth("ZB WAIT"), 0, u8g2_font_6x10_tf);
  }
  oled.drawHLine(0, 11, OLED_W);
  drawCentered("Tap Your Card", 22, u8g2_font_helvB12_tf);
  oled.setFont(u8g2_font_5x7_tf);
  oled.drawStr(0, 56, "SERVER AUTH");
  const String id = String("ID ") + deviceShortId;
  oled.drawStr(OLED_W - oled.getStrWidth(id.c_str()), 56, id.c_str());
  oled.sendBuffer();
}
void drawWaiting(){
  oled.clearBuffer();
  drawCentered("CEK KARTU...", 4, u8g2_font_7x14B_tf);
  drawCentered(String("RFID ") + shorten(pendingCard,10), 26, u8g2_font_6x10_tf);
  if(Zigbee.connected()) drawCentered("Menunggu server", 46, u8g2_font_6x10_tf);
  else drawInvertedCentered("ZB OFF", 46, u8g2_font_6x10_tf);
  oled.sendBuffer();
}
void drawDenied(){
  oled.clearBuffer();
  drawInvertedCentered("DITOLAK", 4, u8g2_font_helvB14_tf);
  drawCentered("Kartu tidak terdaftar", 34, u8g2_font_6x10_tf);
  drawCentered("di dbo.employee", 46, u8g2_font_6x10_tf);
  oled.sendBuffer();
}
void drawActive(){
  oled.clearBuffer();
  // Baris atas: identitas (marquee) + garis pemisah
  drawCentered(identityWindow(), 0, u8g2_font_6x10_tf);
  oled.drawHLine(0, 11, OLED_W);

  // Kolom kiri: NIK, WO, ZB, TGT
  oled.setFont(u8g2_font_6x10_tf);
  oled.drawStr(0, 13, (String("NIK:") + shorten(operatorNik, 8)).c_str());
  oled.drawStr(0, 23, (String("WO :") + shorten(woNumber, 8)).c_str());
  if(Zigbee.connected()){
    oled.drawStr(0, 33, "ZB :OK");
  } else {
    drawInverted("ZB :OFF", 2, 33, u8g2_font_6x10_tf);
  }
  oled.drawStr(0, 43, "TGT:-/j");

  // Kolom kanan: kotak OUTPUT + angka besar per proses aktif
  const int bx=72, by=13, bw=56, bh=39;
  oled.drawRFrame(bx, by, bw, bh, 3);
  oled.setFont(u8g2_font_5x7_tf);
  const char* lbl = "OUTPUT";
  oled.drawStr(bx + (bw - (int)oled.getStrWidth(lbl))/2, by + 2, lbl);

  uint32_t shownTotal = (procCount > 0 && activeProcIdx < procCount) ? procTotals[activeProcIdx] : sessionTotal;
  String val = String(shownTotal);
  oled.setFont(val.length() <= 3 ? u8g2_font_logisoso22_tn : u8g2_font_helvB14_tn);
  int vx = bx + (bw - (int)oled.getStrWidth(val.c_str()))/2;
  int vy = val.length() <= 3 ? (by + 12) : (by + 17);
  oled.drawStr(vx < bx+2 ? bx+2 : vx, vy, val.c_str());

  // Baris bawah: nama proses aktif
  oled.setFont(u8g2_font_6x10_tf);
  String prs = String("PRS: ") + shorten(processName, 16);
  oled.drawStr(0, 54, prs.c_str());
  oled.sendBuffer();
}
void refreshScreen(bool force=false){
  const bool joined=Zigbee.connected();
  if(!force && uiMode==lastDrawnMode && joined==lastDrawnJoined) return;
  lastDrawnMode=uiMode;
  lastDrawnJoined=joined;
  if(uiMode==UI_WAITING) drawWaiting();
  else if(uiMode==UI_DENIED) drawDenied();
  else if(uiMode==UI_ACTIVE) drawActive();
  else drawIdle();
}

int nibble(char c){ if(c>='0'&&c<='9')return c-'0'; if(c>='A'&&c<='F')return c-'A'+10; if(c>='a'&&c<='f')return c-'a'+10; return -1; }
bool decodeRFID(const char* source, char* out){
  uint8_t x=0;
  for(int i=0;i<12;i++) if(nibble(source[i])<0)return false;
  for(int i=0;i<10;i+=2) x^=(uint8_t)((nibble(source[i])<<4)|nibble(source[i+1]));
  const uint8_t got=(uint8_t)((nibble(source[10])<<4)|nibble(source[11]));
  if(x!=got)return false;
  char hexId[9];memcpy(hexId,source+2,8);hexId[8]=0;
  uint32_t id=strtoul(hexId,nullptr,16);
  snprintf(out,11,"%010lu",(unsigned long)id);
  return true;
}

void clearSession(){
  logged=false;authPending=false;card="";pendingCard="";sessionTotal=0;
  operatorNik="";operatorName="";processName="";woNumber="-";identityLine="";
  procCount=0;activeProcIdx=0;
  for(uint8_t i=0;i<MAX_PROCS;i++) procTotals[i]=0;
  scrollPos=0;
  uiMode=UI_IDLE;authStartedAt=0;loginHoldUntil=0;
}

void onIdentityFromServer(const String &nik, const String &nama, const String &proses){
  applyIdentity(nik, nama, proses);
  if(logged && uiMode==UI_ACTIVE) uiForceRedraw = true;
}

void onLoginStatusFromServer(uint8_t status){
  Serial.printf("[AUTH] loginStatus=%u pending=%d rfid=%s\n", status, authPending?1:0, pendingCard.c_str());
  if(!authPending){
    // logout paksa dari server — tapi abaikan echo loginStatus=0 segera setelah ALLOW
    if(status==0 && logged){
      if((int32_t)(millis() - loginHoldUntil) < 0){
        Serial.println("[AUTH] ignore server loginStatus=0 (login hold)");
        return;
      }
      Serial.println("[AUTH] server forced logout");
      clearSession();
      markDirty();
      uiForceRedraw = true;
    }
    return;
  }
  if(status==1){
    logged=true;
    card=pendingCard;
    authPending=false;
    sessionTotal=0;
    loginHoldUntil = millis() + LOGIN_HOLD_MS;
    // Kartu sering masih di field → jangan armed sampai benar-benar dijauhkan
    cardArmed = false;
    lastFrameAt = millis();
    // Jangan paksa "OPERATOR" dulu — identity string sering datang SETELAH loginStatus=1.
    // onIdentityFromServer akan refresh marquee saat NIK/NAMA masuk.
    if(operatorName.length()==0){
      operatorName = "...";
      operatorNik = "-";
      processName = "-";
      rebuildIdentityLine();
    } else {
      rebuildIdentityLine();
    }
    uiMode=UI_ACTIVE;
    beep(65);
    markDirty();
    uiForceRedraw = true;
    Serial.printf("[LOGIN] ALLOW RFID=%s NIK=%s NAMA=%s PROSES=%s\n",
      card.c_str(), operatorNik.c_str(), operatorName.c_str(), processName.c_str());
    return;
  }
  // status==0: JANGAN langsung DENY.
  // Z2M sering menulis loginStatus=0 (state lama) sebelum Go sempat ALLOW=1.
  if((millis() - authStartedAt) < 6000){
    Serial.println("[AUTH] ignore early loginStatus=0 (tunggu ALLOW)");
    return;
  }
  authPending=false;
  String denied=pendingCard;
  pendingCard="";
  uiMode=UI_DENIED;
  deniedUntil=millis()+2000;
  beep(170);
  markDirty();
  uiForceRedraw = true;
  Serial.printf("[LOGIN] DENY RFID=%s\n", denied.c_str());
}

void beginAuthRequest(const String &newCard){
  pendingCard=newCard;
  authPending=true;
  authStartedAt=millis();
  logged=false;
  sessionTotal=0;
  card="";
  operatorNik=""; operatorName=""; processName=""; identityLine="";
  uiMode=UI_WAITING;
  refreshScreen(true);
  Serial.printf("[AUTH] REQUEST RFID=%s\n", pendingCard.c_str());
  bool ok = zbAuth.sendAuthRequest(1, pendingCard);
  if(!ok){
    // retry cepat sekali
    delay(30);
    zbAuth.sendAuthRequest(1, pendingCard);
  }
}

void setRFID(const String &newCard) {
  if(authPending){
    Serial.println("[AUTH] IGNORE TAP WHILE WAITING SERVER");
    beep(100);
    return;
  }
  if(!logged){
    if(!Zigbee.connected()){
      Serial.println("[AUTH] DENIED ZIGBEE OFFLINE");
      beep(170);
      return;
    }
    beginAuthRequest(newCard);
    return;
  }
  if(newCard==card){
    // Bounce / kartu belum diangkat setelah login → jangan logout
    if((int32_t)(millis() - loginHoldUntil) < 0){
      Serial.println("[AUTH] ignore same-card logout (login hold)");
      cardArmed = false;
      lastFrameAt = millis();
      return;
    }
    Serial.printf("[LOGOUT] RFID=%s SESSION=%lu\n", card.c_str(), (unsigned long)sessionTotal);
    zbAuth.sendAuthRequest(0, card); // beri tahu server
    clearSession();
    beep(65);
    markDirty();
    refreshScreen(true);
  } else {
    Serial.println("[AUTH] DIFFERENT CARD: LOGOUT CURRENT FIRST");
    beep(170);
  }
}

void readRfid(){
  while(reader.available()){
    int b=reader.read();
    if(b==0x02){inFrame=true;frameLen=0;continue;}
    if(!inFrame)continue;
    if(b==0x03){
      if(frameLen==12){char decoded[11];if(decodeRFID(frame,decoded)){
        lastFrameAt=millis();if(cardArmed){cardArmed=false;setRFID(String(decoded));}
      }}
      inFrame=false;frameLen=0;continue;
    }
    if(frameLen<12)frame[frameLen++]=(char)b;else{inFrame=false;frameLen=0;}
  }
  if(!cardArmed && millis()-lastFrameAt>=RFID_REMOVED_GAP_MS)cardArmed=true;
}

void tickAuthTimeout(){
  if(!authPending) return;
  if(millis()-authStartedAt < AUTH_TIMEOUT_MS) return;
  Serial.println("[AUTH] TIMEOUT — DENY");
  authPending=false;
  pendingCard="";
  uiMode=UI_DENIED;
  deniedUntil=millis()+2000;
  beep(170);
  markDirty();
  refreshScreen(true);
}

void tickDeniedScreen(){
  if(uiMode==UI_DENIED && (int32_t)(millis()-deniedUntil)>=0){
    uiMode=UI_IDLE;
    refreshScreen(true);
  }
}

void readButton(){
  bool sample=digitalRead(PIN_BUTTON);
  if(sample!=lastButtonSample)buttonChangeAt=millis();
  if(millis()-buttonChangeAt>=BUTTON_DEBOUNCE_MS && sample!=stableButton){
    stableButton=sample;
    if(stableButton==LOW){
      if(!logged){ Serial.println("[OUTPUT] DENIED NO LOGIN");beep(170); }
      else if(!Zigbee.connected()){Serial.println("[OUTPUT] DENIED ZIGBEE OFFLINE");beep(170);}
      else if(lifetimeTotal>=16000000UL){Serial.println("[OUTPUT] TOTAL LIMIT REACHED");beep(170);}
      else {
        ++sessionTotal; ++lifetimeTotal;
        if(procCount > 0 && activeProcIdx < procCount) ++procTotals[activeProcIdx];
        prefs.putUInt("life",lifetimeTotal);
        Serial.printf("[OUTPUT] SESSION=%lu LIFETIME=%lu RFID=%s\n",(unsigned long)sessionTotal,(unsigned long)lifetimeTotal,card.c_str());
        beep(45);markDirty();drawActive();
      }
    }
  }
  lastButtonSample=sample;
}

void readProcButton(){
  bool sample=digitalRead(PIN_BTN_PROC);
  if(sample!=lastProcBtnSample) procBtnChangeAt=millis();
  if(millis()-procBtnChangeAt>=BUTTON_DEBOUNCE_MS && sample!=stableProcBtn){
    stableProcBtn=sample;
    if(stableProcBtn==LOW){
      if(!logged || procCount<=1){
        beep(120);
      } else {
        activeProcIdx = (activeProcIdx + 1) % procCount;
        processName = procNames[activeProcIdx];
        Serial.printf("[PROC] SWITCH %u/%u id=%s name=%s\n",
          (unsigned)(activeProcIdx+1), (unsigned)procCount,
          procIds[activeProcIdx].c_str(), processName.c_str());
        if(Zigbee.connected() && procIds[activeProcIdx].length()){
          zbAuth.sendAuthRequest(2, procIds[activeProcIdx]);
        }
        beep(35);
        drawActive();
      }
    }
  }
  lastProcBtnSample=sample;
}

bool reportAnalog(ZigbeeAnalog& ep,uint8_t sourceEp,uint32_t value){
  if(!ep.setAnalogInput((float)value)) return false;
  esp_zb_zcl_report_attr_cmd_t cmd={};
  cmd.zcl_basic_cmd.dst_addr_u.addr_short=0x0000;
  cmd.zcl_basic_cmd.dst_endpoint=1;
  cmd.zcl_basic_cmd.src_endpoint=sourceEp;
  cmd.address_mode=ESP_ZB_APS_ADDR_MODE_16_ENDP_PRESENT;
  cmd.clusterID=ESP_ZB_ZCL_CLUSTER_ID_ANALOG_INPUT;
  cmd.attributeID=ESP_ZB_ZCL_ATTR_ANALOG_INPUT_PRESENT_VALUE_ID;
  cmd.direction=ESP_ZB_ZCL_CMD_DIRECTION_TO_CLI;
  esp_zb_lock_acquire(portMAX_DELAY);
  esp_err_t err=esp_zb_zcl_report_attr_cmd_req(&cmd);
  esp_zb_lock_release();
  return err==ESP_OK;
}

void sendSnapshot(){
  if(!snapshotDirty || !Zigbee.connected())return;
  uint32_t now=millis();
  if(now-snapshotDirtySince<REPORT_COALESCE_MS || now-lastSnapshotAttempt<REPORT_RETRY_MS)return;
  lastSnapshotAttempt=now;
  bool ok = reportAnalog(zbTotal,12,lifetimeTotal);
  Serial.printf("[ZB SNAPSHOT] total=%lu login=%u sent=%s\n",
    (unsigned long)lifetimeTotal, logged?1:0, ok?"OK":"FAIL");
  snapshotDirty=!ok;
}

void setup(){
  pinMode(PIN_BUZZER,OUTPUT);digitalWrite(PIN_BUZZER,LOW);
  pinMode(PIN_BUTTON,INPUT_PULLUP);stableButton=lastButtonSample=digitalRead(PIN_BUTTON);
  pinMode(PIN_BTN_PROC,INPUT_PULLUP);stableProcBtn=lastProcBtnSample=digitalRead(PIN_BTN_PROC);
  Serial.begin(115200);delay(100);
  Serial.println("\nGGI SEWING — CUSTOM CLUSTER AUTH (SIMON-style)");
  prefs.begin("ggi_output",false);lifetimeTotal=prefs.getUInt("life",0);
  loadDeviceIeee();
  Serial.printf("[ZIGBEE] IEEE=%s (ID %s) - cocokkan dengan Zigbee2MQTT\n", deviceIeee.c_str(), deviceShortId.c_str());
  // SPI dulu dengan pin XIAO (tanpa MISO) supaya U8g2 tidak memakai pin default lain.
  SPI.begin(PIN_OLED_SCK,-1,PIN_OLED_MOSI,-1);
  oled.begin();
  oled.setContrast(OLED_CONTRAST);
  oled.setFontPosTop();
  oled.setFontMode(1);
  reader.begin(9600,SERIAL_8N1,PIN_RFID_RX,-1);

  pinMode(3, OUTPUT);
  digitalWrite(3, LOW);
  delay(100);
  pinMode(14, OUTPUT);
  digitalWrite(14, USE_EXTERNAL_ZB_ANTENNA ? HIGH : LOW);
  delay(100);
  Serial.println(USE_EXTERNAL_ZB_ANTENNA ? "[RF] EXTERNAL U.FL ANTENNA" : "[RF] INTERNAL CERAMIC ANTENNA");

  zbTotal.addAnalogInput();
  zbTotal.setAnalogInputApplication(ESP_ZB_ZCL_AI_COUNT_UNITLESS_COUNT);
  zbTotal.setAnalogInputDescription("GGI_OUTPUT_LIFETIME");
  zbTotal.setAnalogInputResolution(1);
  zbTotal.setAnalogInputMinMax(0,16000000);
  zbTotal.setManufacturerAndModel("GGI Robotics","GGI_SEWING_OUTPUT_C6");
  Zigbee.addEndpoint(&zbTotal);

  zbAuth.setManufacturerAndModel("GGI Robotics","GGI_SEWING_OUTPUT_C6");
  zbAuth.onIdentity(onIdentityFromServer);
  zbAuth.onLoginStatus(onLoginStatusFromServer);
  Zigbee.addEndpoint(&zbAuth);

  Zigbee.setPrimaryChannelMask(ESP_ZB_TRANSCEIVER_ALL_CHANNELS_MASK);
  Zigbee.setDebugMode(false);
  Zigbee.setRxOnWhenIdle(true);
  uiMode=UI_IDLE;
  refreshScreen(true);
  Serial.println("[ZIGBEE] Start ED — Permit join ON, dekatkan ke coordinator");
  Serial.printf("[ZIGBEE] factory_reset=%s (set false setelah join OK)\n", FORCE_ZB_FACTORY_RESET?"YES":"NO");
  bool ok=Zigbee.begin(ZIGBEE_END_DEVICE, FORCE_ZB_FACTORY_RESET);
  Serial.println(ok?"[ZIGBEE] Stack started":"[ZIGBEE] START FAILED");
  if(BOOT_BEEP)beep(40);
  lastConnection=Zigbee.connected();
  markDirty();
  refreshScreen(true);
}

void loop(){
  static uint32_t lastPeriodic=0;
  bool joined=Zigbee.connected();
  if(joined!=lastConnection){
    lastConnection=joined;
    Serial.println(joined?"[ZIGBEE] CONNECTED":"[ZIGBEE] DISCONNECTED");
    markDirty();
    if(millis()-lastConnUiAt>=800){
      lastConnUiAt=millis();
      refreshScreen(true);
    }
  }
  if(joined && millis()-lastPeriodic>=PERIODIC_SNAPSHOT_MS){lastPeriodic=millis();markDirty();}
  if(uiForceRedraw){
    uiForceRedraw = false;
    refreshScreen(true);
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
