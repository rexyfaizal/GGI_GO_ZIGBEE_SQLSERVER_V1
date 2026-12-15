#include "ZigbeeGGIAuth.h"
#include "esp_zigbee_cluster.h"
#include "zcl/esp_zigbee_zcl_command.h"
#include <string.h>

uint8_t ZigbeeGGIAuth::_authPayload[GGI_STR_MAX + 1] = {0};
uint8_t ZigbeeGGIAuth::_nik[GGI_STR_MAX + 1] = {0};
uint8_t ZigbeeGGIAuth::_nama[GGI_STR_MAX + 1] = {0};
uint8_t ZigbeeGGIAuth::_proses[GGI_STR_MAX + 1] = {0};
uint8_t ZigbeeGGIAuth::_login = 0;

ZigbeeGGIAuth::ZigbeeGGIAuth(uint8_t endpoint) : ZigbeeEP(endpoint) {
  _ep_id = endpoint;
  _onIdentity = nullptr;
  _onLogin = nullptr;
  _device_id = ESP_ZB_HA_CUSTOM_ATTR_DEVICE_ID;

  _authPayload[0] = 0;
  _nik[0] = 0;
  _nama[0] = 0;
  _proses[0] = 0;
  _login = 0;

  _cluster_list = esp_zb_zcl_cluster_list_create();
  esp_zb_endpoint_config_t ep_cfg = {
      .endpoint = endpoint,
      .app_profile_id = ESP_ZB_AF_HA_PROFILE_ID,
      .app_device_id = ESP_ZB_HA_CUSTOM_ATTR_DEVICE_ID,
      .app_device_version = 0,
  };

  esp_zb_attribute_list_t *basic = esp_zb_basic_cluster_create(NULL);
  esp_zb_attribute_list_t *identify = esp_zb_identify_cluster_create(NULL);
  esp_zb_cluster_list_add_basic_cluster(_cluster_list, basic, ESP_ZB_ZCL_CLUSTER_SERVER_ROLE);
  esp_zb_cluster_list_add_identify_cluster(_cluster_list, identify, ESP_ZB_ZCL_CLUSTER_SERVER_ROLE);

  esp_zb_attribute_list_t *custom = esp_zb_zcl_attr_list_create(GGI_CLUSTER_ID);
  // Uplink auth: reportable string "1|RFID"
  esp_zb_custom_cluster_add_custom_attr(
      custom, GGI_ATTR_AUTH_PAYLOAD, ESP_ZB_ZCL_ATTR_TYPE_CHAR_STRING,
      (esp_zb_zcl_attr_access_t)(ESP_ZB_ZCL_ATTR_ACCESS_READ_ONLY | ESP_ZB_ZCL_ATTR_ACCESS_REPORTING),
      _authPayload);
  esp_zb_custom_cluster_add_custom_attr(
      custom, GGI_ATTR_NIK, ESP_ZB_ZCL_ATTR_TYPE_CHAR_STRING,
      (esp_zb_zcl_attr_access_t)(ESP_ZB_ZCL_ATTR_ACCESS_READ_WRITE | ESP_ZB_ZCL_ATTR_ACCESS_REPORTING),
      _nik);
  esp_zb_custom_cluster_add_custom_attr(
      custom, GGI_ATTR_LOGIN_STATUS, ESP_ZB_ZCL_ATTR_TYPE_U8,
      (esp_zb_zcl_attr_access_t)(ESP_ZB_ZCL_ATTR_ACCESS_READ_WRITE | ESP_ZB_ZCL_ATTR_ACCESS_REPORTING),
      &_login);
  esp_zb_custom_cluster_add_custom_attr(
      custom, GGI_ATTR_OPERATOR_NAME, ESP_ZB_ZCL_ATTR_TYPE_CHAR_STRING,
      (esp_zb_zcl_attr_access_t)(ESP_ZB_ZCL_ATTR_ACCESS_READ_WRITE | ESP_ZB_ZCL_ATTR_ACCESS_REPORTING),
      _nama);
  esp_zb_custom_cluster_add_custom_attr(
      custom, GGI_ATTR_PROCESS_NAME, ESP_ZB_ZCL_ATTR_TYPE_CHAR_STRING,
      (esp_zb_zcl_attr_access_t)(ESP_ZB_ZCL_ATTR_ACCESS_READ_WRITE | ESP_ZB_ZCL_ATTR_ACCESS_REPORTING),
      _proses);
  esp_zb_cluster_list_add_custom_cluster(_cluster_list, custom, ESP_ZB_ZCL_CLUSTER_SERVER_ROLE);

  _ep_config = ep_cfg;
}

void ZigbeeGGIAuth::onIdentity(void (*cb)(const String &, const String &, const String &)) {
  _onIdentity = cb;
}

void ZigbeeGGIAuth::onLoginStatus(void (*cb)(uint8_t)) {
  _onLogin = cb;
}

String ZigbeeGGIAuth::zclToString(const uint8_t *zcl) {
  if (!zcl) return "";
  uint8_t n = zcl[0];
  if (n == 0 || n > GGI_STR_MAX) return "";
  char tmp[GGI_STR_MAX + 1];
  memcpy(tmp, zcl + 1, n);
  tmp[n] = 0;
  return String(tmp);
}

void ZigbeeGGIAuth::notifyIdentity() {
  if (!_onIdentity) return;
  _onIdentity(zclToString(_nik), zclToString(_nama), zclToString(_proses));
}

static bool copyZclString(uint8_t *dst, const esp_zb_zcl_attribute_data_t &data) {
  // Terima CHAR_STR / OCTET_STR / LONG_CHAR (semua length-prefixed)
  const uint8_t t = data.type;
  const bool okType =
      t == ESP_ZB_ZCL_ATTR_TYPE_CHAR_STRING ||
      t == ESP_ZB_ZCL_ATTR_TYPE_OCTET_STRING ||
      t == 0x44; // LONG_CHAR_STRING (beberapa SDK tidak expose macro)
  if (!okType || !data.value) {
    Serial.printf("[GGI] skip string type=%u size=%u\n", (unsigned)t, (unsigned)data.size);
    return false;
  }
  const uint8_t *p = (const uint8_t *)data.value;
  uint8_t n = p[0];
  if (n > GGI_STR_MAX) n = GGI_STR_MAX;
  // beberapa stack kirim size=payload tanpa length byte di value[0]
  if (data.size > 0 && data.size <= GGI_STR_MAX && n > data.size) {
    n = (uint8_t)data.size;
    dst[0] = n;
    memcpy(dst + 1, p, n);
  } else {
    dst[0] = n;
    if (n) memcpy(dst + 1, p + 1, n);
  }
  dst[n + 1] = 0;
  return true;
}

void ZigbeeGGIAuth::zbAttributeSet(const esp_zb_zcl_set_attr_value_message_t *message) {
  if (!message) return;
  if (message->info.cluster != GGI_CLUSTER_ID) return;

  const uint16_t attr = message->attribute.id;
  Serial.printf("[GGI] attrSet id=0x%04X type=%u size=%u\n",
                (unsigned)attr, (unsigned)message->attribute.data.type,
                (unsigned)message->attribute.data.size);

  if (attr == GGI_ATTR_NIK) {
    if (!copyZclString(_nik, message->attribute.data)) return;
    Serial.printf("[GGI] NIK='%s'\n", zclToString(_nik).c_str());
    notifyIdentity();
  } else if (attr == GGI_ATTR_OPERATOR_NAME) {
    if (!copyZclString(_nama, message->attribute.data)) return;
    Serial.printf("[GGI] NAMA='%s'\n", zclToString(_nama).c_str());
    notifyIdentity();
  } else if (attr == GGI_ATTR_PROCESS_NAME) {
    if (!copyZclString(_proses, message->attribute.data)) return;
    Serial.printf("[GGI] PROSES='%s'\n", zclToString(_proses).c_str());
    notifyIdentity();
  } else if (attr == GGI_ATTR_LOGIN_STATUS && message->attribute.data.type == ESP_ZB_ZCL_ATTR_TYPE_U8) {
    _login = *(const uint8_t *)message->attribute.data.value;
    Serial.printf("[GGI] LOGIN_STATUS=%u\n", (unsigned)_login);
    if (_onLogin) _onLogin(_login);
  }
}

bool ZigbeeGGIAuth::sendAuthRequest(uint8_t action, const String &rfid) {
  // Sama pola report Analog Input yang sudah OK di device ini.
  String payload = String(action) + "|" + rfid;
  if (payload.length() > GGI_STR_MAX) payload = payload.substring(0, GGI_STR_MAX);

  _authPayload[0] = (uint8_t)payload.length();
  memcpy(_authPayload + 1, payload.c_str(), _authPayload[0]);
  _authPayload[_authPayload[0] + 1] = 0;

  esp_zb_lock_acquire(portMAX_DELAY);
  esp_zb_zcl_status_t st = esp_zb_zcl_set_attribute_val(
      _ep_id,
      GGI_CLUSTER_ID,
      ESP_ZB_ZCL_CLUSTER_SERVER_ROLE,
      GGI_ATTR_AUTH_PAYLOAD,
      _authPayload,
      false);

  esp_zb_zcl_report_attr_cmd_t cmd = {};
  cmd.zcl_basic_cmd.dst_addr_u.addr_short = 0x0000;
  cmd.zcl_basic_cmd.dst_endpoint = 1;
  cmd.zcl_basic_cmd.src_endpoint = _ep_id;
  cmd.address_mode = ESP_ZB_APS_ADDR_MODE_16_ENDP_PRESENT;
  cmd.clusterID = GGI_CLUSTER_ID;
  cmd.attributeID = GGI_ATTR_AUTH_PAYLOAD;
  cmd.direction = ESP_ZB_ZCL_CMD_DIRECTION_TO_CLI;
  esp_err_t err = esp_zb_zcl_report_attr_cmd_req(&cmd);
  esp_zb_lock_release();

  Serial.printf("[GGI] authPayload '%s' set=%d report=%d\n", payload.c_str(), (int)st, (int)err);
  return (st == ESP_ZB_ZCL_STATUS_SUCCESS) && (err == ESP_OK);
}
