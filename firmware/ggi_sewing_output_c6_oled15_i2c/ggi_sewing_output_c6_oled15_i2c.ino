/*
  GGI SMART SEWING RFID OUTPUT — custom cluster auth (pola SIMON)
  XIAO ESP32-C6 + OLED 1.5" COG/SH1107G-02 128x128 (I2C 4-pin) + RFID RDM6300 + button + buzzer

  OLED I2C : SDA=D0(GPIO0) SCL=D2(GPIO2) ADDR=0x3C  VCC=3V3 GND=GND
  RFID RX  : D3(GPIO21)
  Buzzer   : D7(GPIO17)
  Tombol   : D5(GPIO23)
  Antena   : eksternal U.FL (GPIO3 LOW + GPIO14 HIGH)
  Library  : U8g2 by oliver

  EP12 AI : lifetime output total
  EP13    : custom cluster 0xFC10
            CMD/ATTR auth seperti versi SPI

  Sketch SPI 2.42" (ggi_sewing_output_c6) JANGAN diubah — ini versi terpisah.
*/
#include <Arduino.h>
#include <Wire.h>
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

static constexpr uint8_t PIN_OLED_SDA=0;   // D0
static constexpr uint8_t PIN_OLED_SCL=2;   // D2
static constexpr uint8_t OLED_I2C_ADDR=0x3C;
static constexpr uint8_t OLED_CONTRAST=200;
static constexpr uint8_t PIN_RFID_RX=21;   // D3
static constexpr uint8_t PIN_BUZZER=17;    // D7
static constexpr uint8_t PIN_BUTTON=23;    // D5
static constexpr bool USE_EXTERNAL_ZB_ANTENNA=true; // sama seperti versi OLED SPI: U.FL
// true sekali saat join pertama / steering gagal terus, lalu kembalikan false
static constexpr bool FORCE_ZB_FACTORY_RESET=true;
static constexpr bool BOOT_BEEP=false;
static constexpr uint32_t BUTTON_DEBOUNCE_MS=35;
static constexpr uint32_t RFID_REMOVED_GAP_MS=1200;
static constexpr uint32_t REPORT_RETRY_MS=3000;
static constexpr uint32_t REPORT_COALESCE_MS=250;
static constexpr uint32_t PERIODIC_SNAPSHOT_MS=30000;
static constexpr uint32_t AUTH_TIMEOUT_MS=12000;
static constexpr uint32_t LOGIN_HOLD_MS=3000;

// COG/SH1107G-02 128x128. Kalau bergeser/kosong coba:
//   U8G2_SH1107_PIMORONI_128X128_F_HW_I2C
//   U8G2_SH1107_128X128_F_HW_I2C
U8G2_SH1107_SEEED_128X128_F_HW_I2C oled(U8G2_R0, /* reset=*/ U8X8_PIN_NONE);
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
String operatorNik="", operatorName="", processName="";
String identityLine="";
bool lastConnection=false, snapshotDirty=true;
uint32_t snapshotDirtySince=0, lastSnapshotAttempt=0;
uint32_t beepUntil=0; bool beeping=false;
bool lastButtonSample=HIGH, stableButton=HIGH;
uint32_t buttonChangeAt=0;
char frame[13]={0}; uint8_t frameLen=0; bool inFrame=false;
uint32_t lastFrameAt=0; bool cardArmed=true;
uint32_t scrollAt=0;
uint16_t scrollPos=0;

enum UiMode : uint8_t { UI_IDLE=0, UI_WAITING=1, UI_ACTIVE=2, UI_DENIED=3 };
UiMode uiMode=UI_IDLE;
UiMode lastDrawnMode=(UiMode)255;
bool lastDrawnJoined=false;
uint32_t deniedUntil=0;
uint32_t lastConnUiAt=0;

String shorten(String value, size_t n) { return value.length()>n?value.substring(0,n):value; }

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

// ---- OLED 128x128 SH1107 (y = sisi ATAS teks) ----
static constexpr int OLED_W=128;
static constexpr int OLED_H=128;
static constexpr uint8_t SMALL_CHARS=21;

void drawCentered(const char* text, int y, const uint8_t* font){
  oled.setFont(font);
  int x=(OLED_W-(int)oled.getStrWidth(text))/2;
  oled.drawStr(x<0?0:x, y, text);
}
void drawCentered(const String& text, int y, const uint8_t* font){ drawCentered(text.c_str(), y, font); }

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

String identityWindow(){
  if(identityLine.length() <= SMALL_CHARS) return identityLine;
  const String loop = identityLine + "   ";
  const uint16_t start = scrollPos % loop.length();
  String doubled = loop + loop;
  return doubled.substring(start, start + SMALL_CHARS);
}

void drawActive();

void applyIdentity(const String &nik, const String &nama, const String &proses){
  if(nik.length()) operatorNik = nik;
  if(nama.length()) operatorName = nama;
  if(proses.length()) processName = proses;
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
  oled.drawStr(0, 4, "RFID");
  if(Zigbee.connected()){
    oled.drawStr(OLED_W - oled.getStrWidth("ZB OK"), 4, "ZB OK");
  } else {
    drawInverted("ZB WAIT", OLED_W - 2 - oled.getStrWidth("ZB WAIT"), 4, u8g2_font_6x10_tf);
  }
  oled.drawHLine(0, 16, OLED_W);
  drawCentered("GGI SMART", 36, u8g2_font_helvB12_tf);
  drawCentered("SEWING", 54, u8g2_font_helvB12_tf);
  drawCentered("Tap Your Card", 82, u8g2_font_helvB10_tf);
  oled.setFont(u8g2_font_5x7_tf);
  oled.drawStr(0, OLED_H - 12, "SERVER AUTH");
  const String id = String("ID ") + deviceShortId;
  oled.drawStr(OLED_W - oled.getStrWidth(id.c_str()), OLED_H - 12, id.c_str());
  oled.sendBuffer();
}
void drawWaiting(){
  oled.clearBuffer();
  drawCentered("CEK KARTU...", 28, u8g2_font_7x14B_tf);
  drawCentered(String("RFID ") + shorten(pendingCard,10), 56, u8g2_font_6x10_tf);
  if(Zigbee.connected()) drawCentered("Menunggu server", 84, u8g2_font_6x10_tf);
  else drawInvertedCentered("ZB OFF", 84, u8g2_font_6x10_tf);
  oled.sendBuffer();
}
void drawDenied(){
  oled.clearBuffer();
  drawInvertedCentered("DITOLAK", 28, u8g2_font_helvB14_tf);
  drawCentered("Kartu tidak terdaftar", 64, u8g2_font_6x10_tf);
  drawCentered("di dbo.employee", 80, u8g2_font_6x10_tf);
  oled.sendBuffer();
}
void drawActive(){
  oled.clearBuffer();
  drawCentered("GGI SMART SEWING", 2, u8g2_font_6x10_tf);
  oled.drawHLine(0, 13, OLED_W);
  drawCentered(identityWindow(), 18, u8g2_font_6x10_tf);
  drawCentered(shorten(processName, SMALL_CHARS), 32, u8g2_font_6x10_tf);
  drawCentered("OUTPUT (PCS)", 50, u8g2_font_5x7_tf);
  oled.drawRFrame(14, 62, 100, 40, 4);
  drawCentered(String(sessionTotal), 70, u8g2_font_logisoso28_tn);
  if(Zigbee.connected()) drawCentered("ZB OK | BUTTON +1", OLED_H - 14, u8g2_font_5x7_tf);
  else drawInvertedCentered("ZB OFF | LOCK", OLED_H - 14, u8g2_font_5x7_tf);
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
  operatorNik="";operatorName="";processName="";identityLine="";
  scrollPos=0;
  uiMode=UI_IDLE;authStartedAt=0;loginHoldUntil=0;
}

void onIdentityFromServer(const String &nik, const String &nama, const String &proses){
  applyIdentity(nik, nama, proses);
  if(logged && uiMode==UI_ACTIVE) drawActive();
}

void onLoginStatusFromServer(uint8_t status){
  Serial.printf("[AUTH] loginStatus=%u pending=%d rfid=%s\n", status, authPending?1:0, pendingCard.c_str());
  if(!authPending){
    if(status==0 && logged){
      if((int32_t)(millis() - loginHoldUntil) < 0){
        Serial.println("[AUTH] ignore server loginStatus=0 (login hold)");
        return;
      }
      Serial.println("[AUTH] server forced logout");
      clearSession();
      markDirty();
      refreshScreen(true);
    }
    return;
  }
  if(status==1){
    logged=true;
    card=pendingCard;
    authPending=false;
    sessionTotal=0;
    loginHoldUntil = millis() + LOGIN_HOLD_MS;
    cardArmed = false;
    lastFrameAt = millis();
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
    refreshScreen(true);
    Serial.printf("[LOGIN] ALLOW RFID=%s NIK=%s NAMA=%s PROSES=%s\n",
      card.c_str(), operatorNik.c_str(), operatorName.c_str(), processName.c_str());
    return;
  }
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
  refreshScreen(true);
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
    if((int32_t)(millis() - loginHoldUntil) < 0){
      Serial.println("[AUTH] ignore same-card logout (login hold)");
      cardArmed = false;
      lastFrameAt = millis();
      return;
    }
    Serial.printf("[LOGOUT] RFID=%s SESSION=%lu\n", card.c_str(), (unsigned long)sessionTotal);
    zbAuth.sendAuthRequest(0, card);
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
        prefs.putUInt("life",lifetimeTotal);
        Serial.printf("[OUTPUT] SESSION=%lu LIFETIME=%lu RFID=%s\n",(unsigned long)sessionTotal,(unsigned long)lifetimeTotal,card.c_str());
        beep(45);markDirty();drawActive();
      }
    }
  }
  lastButtonSample=sample;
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
  Serial.begin(115200);delay(100);
  Serial.println("\nGGI SEWING — OLED 1.5 SH1107G-02 I2C (SIMON-style auth)");
  prefs.begin("ggi_output",false);lifetimeTotal=prefs.getUInt("life",0);
  loadDeviceIeee();
  Serial.printf("[ZIGBEE] IEEE=%s (ID %s) - cocokkan dengan Zigbee2MQTT\n", deviceIeee.c_str(), deviceShortId.c_str());

  Wire.begin(PIN_OLED_SDA, PIN_OLED_SCL);
  oled.setI2CAddress(OLED_I2C_ADDR << 1); // U8g2 pakai 8-bit addr
  oled.begin();
  oled.setContrast(OLED_CONTRAST);
  oled.setFontPosTop();
  oled.setFontMode(1);
  reader.begin(9600,SERIAL_8N1,PIN_RFID_RX,-1);

  // RF XIAO C6: GPIO3 LOW enable, GPIO14 HIGH = U.FL eksternal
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
  readRfid();
  readButton();
  tickAuthTimeout();
  tickDeniedScreen();
  tickIdentityScroll();
  tickBuzzer();
  sendSnapshot();
  delay(1);
}
