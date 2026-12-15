/*
  GGI Auth endpoint — custom cluster 0xFC10 (pola SIMON, uplink via ATTR report).
  EP13 server:
    ATTR 0x0001 authPayload   CHAR_STR  report "action|rfid" (ESP -> Z2M)
    ATTR 0x0002 nik           CHAR_STR  (Z2M -> ESP)
    ATTR 0x0003 loginStatus   UINT8     (Z2M -> ESP) 1=ALLOW 0=DENY
    ATTR 0x0004 operatorName  CHAR_STR
    ATTR 0x0005 processName   CHAR_STR
*/
#pragma once
#include "ZigbeeEP.h"
#include "ha/esp_zigbee_ha_standard.h"

#define GGI_CLUSTER_ID           0xFC10
#define GGI_ATTR_AUTH_PAYLOAD    0x0001
#define GGI_ATTR_NIK             0x0002
#define GGI_ATTR_LOGIN_STATUS    0x0003
#define GGI_ATTR_OPERATOR_NAME   0x0004
#define GGI_ATTR_PROCESS_NAME    0x0005
#define GGI_STR_MAX              128

class ZigbeeGGIAuth : public ZigbeeEP {
public:
  ZigbeeGGIAuth(uint8_t endpoint = 13);

  void onIdentity(void (*cb)(const String &nik, const String &nama, const String &proses));
  void onLoginStatus(void (*cb)(uint8_t status));

  // Set authPayload + report attribute ke coordinator (lebih andal daripada custom cmd)
  bool sendAuthRequest(uint8_t action, const String &rfid);

  void zbAttributeSet(const esp_zb_zcl_set_attr_value_message_t *message) override;

private:
  static uint8_t _authPayload[GGI_STR_MAX + 1];
  static uint8_t _nik[GGI_STR_MAX + 1];
  static uint8_t _nama[GGI_STR_MAX + 1];
  static uint8_t _proses[GGI_STR_MAX + 1];
  static uint8_t _login;

  uint8_t _ep_id;
  void (*_onIdentity)(const String &, const String &, const String &);
  void (*_onLogin)(uint8_t);

  static String zclToString(const uint8_t *zcl);
  void notifyIdentity();
};
