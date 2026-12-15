const API_BASE = import.meta.env.VITE_API_BASE || 'http://127.0.0.1:8090';
const PIN_KEY = 'gistex_spv_pin';

// PIN disimpan di sessionStorage: hilang saat tab / browser ditutup.
export const getPin = () => sessionStorage.getItem(PIN_KEY) || '';
export const setPin = (v) => sessionStorage.setItem(PIN_KEY, v);
export const clearPin = () => sessionStorage.removeItem(PIN_KEY);

async function request(method, path, { params = {}, body } = {}) {
  const qs = new URLSearchParams(
    Object.entries(params).filter(([, v]) => v !== undefined && v !== null)
  ).toString();
  const headers = {};
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  // Semua endpoint Location (termasuk GET) hanya untuk SPV.
  if (path.startsWith('/api/location')) headers['X-SPV-PIN'] = getPin();
  const res = await fetch(`${API_BASE}${path}${qs ? `?${qs}` : ''}`, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) {
    const text = (await res.text()).trim();
    throw new Error(text || `HTTP ${res.status}`);
  }
  return res.json();
}

// ---- Dashboard (baca saja, terbuka) ----
export const fetchSummary = (date) => request('GET', '/api/dashboard/summary', { params: { date } });
export const fetchLines = (date) => request('GET', '/api/dashboard/lines', { params: { date } });
export const fetchMachines = (date, line) =>
  request('GET', '/api/dashboard/machines', { params: { date, line: line || '' } });

// ---- Location (khusus SPV, wajib PIN) ----
export const verifyPin = () => request('POST', '/api/location/verify', { body: {} });
export const locLines = () => request('GET', '/api/location/lines');
export const locCreateLine = (name, factory, lineType) =>
  request('POST', '/api/location/lines', { body: { name, factory, line_type: lineType } });
export const locSetLineType = (lineId, lineType) =>
  request('POST', `/api/location/lines/${lineId}/type`, { body: { line_type: lineType } });
export const locDeleteLine = (lineId) => request('DELETE', `/api/location/lines/${lineId}`);
export const locEmployees = (q) => request('GET', '/api/location/employees', { params: { q } });
export const locOperators = (lineId) => request('GET', `/api/location/lines/${lineId}/operators`);
export const locAddOperator = (lineId, nik) =>
  request('POST', `/api/location/lines/${lineId}/operators`, { body: { nik, updated_by: 'SPV' } });
export const locImportOperators = (lineId, rows) =>
  request('POST', `/api/location/lines/${lineId}/operators/import`, { body: { rows } });
export const locRemoveOperator = (lineId, nik) =>
  request('POST', `/api/location/lines/${lineId}/operators/remove`, { body: { nik } });

// WO per line + proses per operator
export const locLineWO = (lineId) => request('GET', `/api/location/lines/${lineId}/wo`);
export const locLineProcesses = (lineId) => request('GET', `/api/location/lines/${lineId}/processes`);
export const locSetOperatorProcess = (lineId, nik, smvProcessId, opts = {}) =>
  request('POST', `/api/location/lines/${lineId}/operators/process`, {
    body: {
      nik,
      smv_process_id: smvProcessId,
      action: opts.action || '',
      replace_process_id: opts.replaceProcessId || 0,
      updated_by: 'SPV',
    },
  });

// Daftar kartu RFID (dbo.employee)
export const rfidEmployees = (q) => request('GET', '/api/rfid/employees', { params: { q: q || '' } });
export const rfidAssign = (nik, rfidNo) =>
  request('POST', '/api/rfid/assign', { body: { nik, rfid_no: rfidNo } });

// Integrasi API GCC (mapping line + sync operator/proses/mesin/target)
export const gccLines = (sub) => request('GET', '/api/location/gcc/lines', { params: { sub: sub || '' } });
export const locLineGccGet = (lineId) => request('GET', `/api/location/lines/${lineId}/gcc`);
export const locLineGccSet = (lineId, payload) =>
  request('POST', `/api/location/lines/${lineId}/gcc`, { body: payload });
export const locLineGccWOs = (lineId) => request('GET', `/api/location/lines/${lineId}/gcc/wos`);
export const locLineGccSync = (lineId, payload) =>
  request('POST', `/api/location/lines/${lineId}/gcc/sync`, { body: payload });

export { API_BASE };
