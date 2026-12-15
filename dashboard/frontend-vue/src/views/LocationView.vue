<script setup>
import { ref, computed, watch, onMounted } from 'vue';
import * as XLSX from 'xlsx';
import * as api from '../api.js';
import ProcessPicker from '../components/ProcessPicker.vue';

const FACTORIES = ['GM1', 'GM2', 'GM3'];

// ---- Akses SPV (aktif hanya jika backend memakai DASHBOARD_SPV_PIN) ----
const pin = ref('');
const pinOk = ref(false);
const pinError = ref('');

// ---- Pesan ----
const message = ref('');
const isError = ref(false);
function notify(text, error = false) {
  message.value = text;
  isError.value = error;
}

// ---- Data ----
const lines = ref([]);
const selectedFactory = ref('GM1'); // '' = Lainnya (factory di luar GM1-GM3)
const selectedLineId = ref(0);
const newLineName = ref('');
const newLineType = ref(''); // 'OFFLINE' | 'ASSEMBLING'
const operators = ref([]);
const searchText = ref('');
const results = ref([]);
const busy = ref(false);
const lineWO = ref(null); // WO aktif di line terpilih
const processes = ref([]); // proses milik WO aktif

const factoryKey = (l) => {
  const f = (l.factory || '').trim();
  return FACTORIES.includes(f) ? f : '';
};

const factoryTabs = computed(() => {
  const keys = FACTORIES.map((f) => ({ key: f, label: f }));
  if (lines.value.some((l) => factoryKey(l) === '')) keys.push({ key: '', label: 'Lainnya' });
  return keys.map((t) => {
    const inFactory = lines.value.filter((l) => factoryKey(l) === t.key);
    return {
      ...t,
      lineCount: inFactory.length,
      operatorCount: inFactory.reduce((n, l) => n + Number(l.assigned_operators || 0), 0),
    };
  });
});

const linesInFactory = computed(() => lines.value.filter((l) => factoryKey(l) === selectedFactory.value));
const selectedLine = computed(() => linesInFactory.value.find((l) => l.id === selectedLineId.value) || null);
const canAddLine = computed(
  () => selectedFactory.value !== '' && newLineName.value.trim() !== '' && newLineType.value !== '',
);

function lineTypeLabel(t) {
  if (t === 'OFFLINE') return 'Line Preparation';
  if (t === 'ASSEMBLING') return 'Assembling';
  return 'Belum diset';
}

function debounce(fn, ms) {
  let t;
  return (...args) => {
    clearTimeout(t);
    t = setTimeout(() => fn(...args), ms);
  };
}

// ---- PIN ----
async function login() {
  pinError.value = '';
  api.setPin(pin.value.trim());
  try {
    await api.verifyPin();
    pinOk.value = true;
    pin.value = '';
    await loadLines();
    await syncGccBranchFromFactory();
  } catch (e) {
    api.clearPin();
    pinOk.value = false;
    pinError.value = e.message;
  }
}

function logout() {
  api.clearPin();
  pinOk.value = false;
  lines.value = [];
  operators.value = [];
  results.value = [];
  lineWO.value = null;
  processes.value = [];
  message.value = '';
}

// ---- Line ----
function ensureSelection() {
  if (!linesInFactory.value.some((l) => l.id === selectedLineId.value)) {
    selectedLineId.value = linesInFactory.value[0]?.id || 0;
  }
}

async function loadLines() {
  try {
    const r = await api.locLines();
    lines.value = r.items || [];
    ensureSelection();
  } catch (e) {
    notify(e.message, true);
  }
}

async function createLine() {
  const name = newLineName.value.trim();
  if (!name) return;
  if (selectedFactory.value === '') return notify('Pilih GM1, GM2, atau GM3 dulu.', true);
  if (!newLineType.value) return notify('Pilih jenis line: Offline atau Assembling.', true);
  try {
    await api.locCreateLine(name, selectedFactory.value, newLineType.value);
    const chosenType = newLineType.value;
    newLineName.value = '';
    newLineType.value = '';
    await loadLines();
    const created = linesInFactory.value.find((l) => l.name === name);
    if (created) selectedLineId.value = created.id;
    notify(`${selectedFactory.value} · ${name} (${lineTypeLabel(chosenType)}) ditambahkan.`);
  } catch (e) {
    notify(e.message, true);
  }
}

async function setLineType(type) {
  if (!selectedLine.value || selectedLine.value.line_type === type) return;
  try {
    await api.locSetLineType(selectedLine.value.id, type);
    await loadLines();
    notify(`Jenis ${lineLabel()} diubah ke ${lineTypeLabel(type)}.`);
  } catch (e) {
    notify(e.message, true);
  }
}

async function deleteSelectedLine() {
  if (!selectedLine.value) return;
  const label = lineLabel();
  if (!confirm(`Hapus line ${label}? Penempatan aktif & mapping GCC akan dilepas, tetapi data output yang sudah masuk tetap aman.`)) {
    return;
  }
  busy.value = true;
  try {
    await api.locDeleteLine(selectedLine.value.id);
    notify(`Line ${label} dihapus.`);
    selectedLineId.value = null;
    await loadLines();
  } catch (e) {
    notify(e.message, true);
  } finally {
    busy.value = false;
  }
}

// ---- Operator di line ----
async function loadOperators() {
  if (!selectedLineId.value) {
    operators.value = [];
    return;
  }
  try {
    const r = await api.locOperators(selectedLineId.value);
    operators.value = r.items || [];
  } catch (e) {
    notify(e.message, true);
  }
}

const runSearch = debounce(async () => {
  const q = searchText.value.trim();
  if (q.length < 2) {
    results.value = [];
    return;
  }
  try {
    const r = await api.locEmployees(q);
    results.value = r.items || [];
  } catch (e) {
    notify(e.message, true);
  }
}, 300);

function isInSelectedLine(nik) {
  return operators.value.some((o) => o.nik === nik);
}

function lineLabel() {
  return selectedLine.value ? `${selectedFactory.value || 'Lainnya'} · ${selectedLine.value.name}` : '';
}

async function addOperator(emp) {
  if (!selectedLine.value) return notify('Pilih line dulu.', true);
  busy.value = true;
  try {
    const r = await api.locAddOperator(selectedLineId.value, emp.nik);
    if (r.already) {
      notify(`${emp.nama} sudah ada di ${lineLabel()}.`);
    } else if (r.moved_from) {
      notify(`${emp.nama} dipindah dari ${r.moved_from} ke ${lineLabel()}.`);
    } else {
      notify(`${emp.nama} ditambahkan ke ${lineLabel()}.`);
    }
    await Promise.all([loadOperators(), loadLines()]);
  } catch (e) {
    notify(e.message, true);
  } finally {
    busy.value = false;
  }
}

async function removeOperator(op) {
  if (!confirm(`Lepas ${op.nama} dari ${lineLabel()}?`)) return;
  busy.value = true;
  try {
    await api.locRemoveOperator(selectedLineId.value, op.nik);
    notify(`${op.nama} dilepas dari ${lineLabel()}.`);
    await Promise.all([loadOperators(), loadLines()]);
  } catch (e) {
    notify(e.message, true);
  } finally {
    busy.value = false;
  }
}

// ---- WO di line ----
async function loadLineWO() {
  if (!selectedLineId.value) {
    lineWO.value = null;
    processes.value = [];
    return;
  }
  try {
    const [w, p] = await Promise.all([
      api.locLineWO(selectedLineId.value),
      api.locLineProcesses(selectedLineId.value),
    ]);
    lineWO.value = w.wo || null;
    processes.value = p.items || [];
  } catch (e) {
    notify(e.message, true);
  }
}

const addingFor = ref({}); // nik -> true saat sedang klik tombol "+ Proses"
const fileInputRef = ref(null);
const importErrors = ref([]);

function exportExcel() {
  if (!selectedLine.value) return notify('Pilih line dulu.', true);
  const rows = operators.value.map((o) => ({ NIK: o.nik, Nama: o.nama }));
  if (rows.length === 0) {
    rows.push({ NIK: '92200244', Nama: '(opsional, abaikan saat import)' });
  }
  const wb = XLSX.utils.book_new();
  const wsOp = XLSX.utils.json_to_sheet(rows);
  wsOp['!cols'] = [{ wch: 16 }, { wch: 30 }];
  XLSX.utils.book_append_sheet(wb, wsOp, 'Operator');

  const safeName = lineLabel().replace(/[^a-zA-Z0-9_-]+/g, '_');
  XLSX.writeFile(wb, `Operator_${safeName}.xlsx`);
  notify(`Template Excel ${lineLabel()} diunduh.`);
}

function triggerImport() {
  if (!selectedLine.value) return notify('Pilih line dulu.', true);
  fileInputRef.value?.click();
}

async function handleImportFile(ev) {
  const file = ev.target.files?.[0];
  ev.target.value = '';
  if (!file || !selectedLine.value) return;
  busy.value = true;
  importErrors.value = [];
  try {
    const buf = await file.arrayBuffer();
    const wb = XLSX.read(buf, { type: 'array' });
    const ws = wb.Sheets[wb.SheetNames[0]];
    const raw = XLSX.utils.sheet_to_json(ws, { defval: '' });
    const rows = raw
      .map((r) => {
        const keys = Object.keys(r);
        const kNik = keys.find((k) => k.trim().toLowerCase() === 'nik');
        return { nik: String(kNik ? r[kNik] : '').trim(), proses: '' };
      })
      .filter((r) => r.nik !== '');
    if (rows.length === 0) {
      notify('File Excel tidak memiliki kolom NIK yang terisi.', true);
      return;
    }
    const res = await api.locImportOperators(selectedLineId.value, rows);
    importErrors.value = res.errors || [];
    const summary = `Import selesai: +${res.added_operators} operator` +
      (importErrors.value.length ? ` (${importErrors.value.length} catatan)` : '');
    notify(summary, importErrors.value.length > 0 && res.added_operators === 0);
    await Promise.all([loadOperators(), loadLines()]);
  } catch (e) {
    notify(e.message || 'Gagal import Excel', true);
  } finally {
    busy.value = false;
  }
}

function opProcesses(o) {
  return Array.isArray(o.processes) ? o.processes : [];
}

// Jumlah proses dari hasil sync GCC (per operator), bukan dari daftar proses lama.
const syncProcessCount = computed(() =>
  operators.value.reduce((n, o) => n + opProcesses(o).length, 0),
);

async function addProcess(op, value) {
  const pid = Number(value) || 0;
  if (!pid) {
    addingFor.value[op.nik] = false;
    return;
  }
  busy.value = true;
  try {
    const r = await api.locSetOperatorProcess(selectedLineId.value, op.nik, pid, { action: 'add' });
    const name = processes.value.find((p) => p.id === pid)?.nama_proses;
    notify(r.already ? `${op.nama}: proses "${name}" sudah ada.` : `${op.nama}: tambah proses "${name}".`);
    addingFor.value[op.nik] = false;
  } catch (e) {
    notify(e.message, true);
  } finally {
    busy.value = false;
    await loadOperators();
  }
}

async function changeProcess(op, oldPid, newValue) {
  const pid = Number(newValue) || 0;
  busy.value = true;
  try {
    if (!pid) {
      await api.locSetOperatorProcess(selectedLineId.value, op.nik, 0, {
        action: 'remove',
        replaceProcessId: oldPid,
      });
      notify(`${op.nama}: proses dihapus.`);
    } else {
      await api.locSetOperatorProcess(selectedLineId.value, op.nik, pid, {
        action: 'replace',
        replaceProcessId: oldPid,
      });
      const name = processes.value.find((p) => p.id === pid)?.nama_proses;
      notify(`${op.nama}: proses "${name}".`);
    }
  } catch (e) {
    notify(e.message, true);
  } finally {
    busy.value = false;
    await loadOperators();
  }
}

const fmt1 = (v) => (v === null || v === undefined ? '-' : Number(v).toFixed(1));
const fmtCeil = (v) => {
  if (v === null || v === undefined || v === '') return '-';
  const n = Number(v);
  if (!Number.isFinite(n) || n <= 0) return '-';
  return Math.ceil(n).toLocaleString('id-ID');
};

// ---- Sync API GCC ----
const gccSub = ref('MJ1');
const gccLineOptions = ref([]);
const gccMapping = ref(null);
const gccSelectedId = ref(0);
const gccWoOptions = ref([]);
const gccSelectedWo = ref('');
const gccSyncInfo = ref('');
const gccBusy = ref(false);

// Factory dashboard GM1/GM2/GM3 → branch API GCC MJ1/MJ2/MJ3
function factoryToGccBranch(factory) {
  const m = { GM1: 'MJ1', GM2: 'MJ2', GM3: 'MJ3' };
  return m[factory] || '';
}

async function loadGccLineOptions() {
  const sub = gccSub.value.trim();
  if (!sub) {
    gccLineOptions.value = [];
    return;
  }
  try {
    const r = await api.gccLines(sub);
    gccLineOptions.value = r.items || [];
  } catch (e) {
    gccLineOptions.value = [];
    notify(`Gagal muat daftar line GCC: ${e.message}`, true);
  }
}

async function syncGccBranchFromFactory() {
  const branch = factoryToGccBranch(selectedFactory.value);
  if (!branch) {
    gccSub.value = '';
    gccLineOptions.value = [];
    return;
  }
  gccSub.value = branch;
  await loadGccLineOptions();
}

async function loadGccMapping() {
  gccMapping.value = null;
  gccSelectedId.value = 0;
  gccSyncInfo.value = '';
  if (!selectedLineId.value) return;
  try {
    const r = await api.locLineGccGet(selectedLineId.value);
    if (r.mapped) {
      gccMapping.value = r;
      gccSelectedId.value = r.gcc_line_id;
      if (r.gcc_branch) gccSub.value = r.gcc_branch;
    }
  } catch {
    // abaikan jika belum migrasi
  }
}

async function loadGccWOs() {
  gccWoOptions.value = [];
  gccSelectedWo.value = '';
  if (!selectedLineId.value || !gccMapping.value) return;
  try {
    const r = await api.locLineGccWOs(selectedLineId.value);
    gccWoOptions.value = r.items || [];
    const cur = lineWO.value?.wo_no || '';
    if (cur && gccWoOptions.value.some((w) => w.wo_no === cur)) {
      gccSelectedWo.value = cur;
    } else if (gccWoOptions.value.length) {
      gccSelectedWo.value = gccWoOptions.value[0].wo_no;
    }
  } catch (e) {
    notify(e.message, true);
  }
}

async function saveGccMapping() {
  if (!selectedLineId.value || !gccSelectedId.value) return;
  const found = gccLineOptions.value.find((x) => x.id === Number(gccSelectedId.value));
  gccBusy.value = true;
  try {
    await api.locLineGccSet(selectedLineId.value, {
      gcc_line_id: Number(gccSelectedId.value),
      gcc_branch: found?.sub || gccSub.value.trim(),
      gcc_line_label: found?.label || `Line ${gccSelectedId.value}`,
      updated_by: 'SPV',
    });
    await loadGccMapping();
    await loadGccWOs();
    notify('Mapping Line GCC berhasil disimpan.');
  } catch (e) {
    notify(e.message, true);
  } finally {
    gccBusy.value = false;
  }
}

async function syncFromGcc() {
  if (!selectedLineId.value) return;
  gccBusy.value = true;
  try {
    const r = await api.locLineGccSync(selectedLineId.value, {
      wo_no: gccSelectedWo.value || '',
      updated_by: 'SPV',
    });
    gccSyncInfo.value = `WO ${r.wo_no} · Sesi ${r.code_session} · Shift ${r.shift_no} (dari GCC) · ${r.operators_synced} operator · ${r.processes_synced} proses (${r.synced_at_wib})`;
    notify(`Sync GCC berhasil: ${r.operators_synced} operator, ${r.processes_synced} proses.`);
    await Promise.all([loadOperators(), loadLineWO(), loadLines()]);
  } catch (e) {
    notify(e.message, true);
  } finally {
    gccBusy.value = false;
  }
}

async function loadLineDetail() {
  await Promise.all([loadOperators(), loadLineWO(), loadGccMapping()]);
  await loadGccWOs();
}

watch(selectedFactory, async () => {
  ensureSelection();
  await syncGccBranchFromFactory();
});
watch(selectedLineId, loadLineDetail);

onMounted(async () => {
  // Jika backend tidak memakai PIN, langsung masuk tanpa layar PIN.
  try {
    const r = await api.verifyPin();
    if (r.pin_required === false) {
      pinOk.value = true;
      await loadLines();
      await syncGccBranchFromFactory();
      return;
    }
  } catch {
    // PIN dibutuhkan atau backend belum siap: lanjut ke layar PIN.
  }
  // Jika PIN masih tersimpan di sesi ini, coba masuk otomatis.
  if (api.getPin()) {
    pin.value = api.getPin();
    login();
  }
});
</script>

<template>
  <main>
    <!-- Layar PIN: hanya tampil jika backend memakai DASHBOARD_SPV_PIN -->
    <section v-if="!pinOk" class="panel pin-gate">
      <h2>Menu Location (khusus SPV)</h2>
      <p class="muted">Masukkan PIN SPV untuk membuka menu ini.</p>
      <div class="tools">
        <input v-model="pin" type="password" placeholder="PIN SPV" autocomplete="off" @keyup.enter="login" />
        <button class="primary" @click="login">Masuk</button>
      </div>
      <p v-if="pinError" class="error">{{ pinError }}</p>
    </section>

    <template v-else>
      <p v-if="message" :class="isError ? 'error' : 'notice'">{{ message }}</p>

      <!-- Langkah 1: pilih Factory -->
      <h2>1. Pilih factory</h2>
      <div class="factory-tabs">
        <button
          v-for="t in factoryTabs"
          :key="t.key || 'other'"
          class="factory-tab"
          :class="{ active: t.key === selectedFactory }"
          @click="selectedFactory = t.key"
        >
          <b>{{ t.label }}</b>
          <small>{{ t.lineCount }} line · {{ t.operatorCount }} operator</small>
        </button>
      </div>

      <div class="loc-layout">
        <!-- Langkah 2: pilih Line -->
        <aside class="panel">
          <h2>2. Pilih line <span class="muted">· {{ selectedFactory || 'Lainnya' }}</span></h2>
          <button
            v-for="l in linesInFactory"
            :key="l.id"
            class="line-item"
            :class="{ active: l.id === selectedLineId }"
            @click="selectedLineId = l.id"
          >
            <b>{{ l.name }}</b>
            <small>{{ l.assigned_operators }} operator · {{ lineTypeLabel(l.line_type) }}</small>
          </button>
          <p v-if="!linesInFactory.length" class="muted">Belum ada line di factory ini.</p>

          <h2>Tambah line di {{ selectedFactory || '...' }}</h2>
          <div class="stack">
            <input
              v-model="newLineName"
              :disabled="selectedFactory === ''"
              placeholder="Nama line (mis. Line 04)"
              maxlength="50"
              @keyup.enter="createLine"
            />
            <div class="type-toggle">
              <button
                type="button"
                class="type-btn"
                :class="{ active: newLineType === 'OFFLINE' }"
                :disabled="selectedFactory === ''"
                @click="newLineType = 'OFFLINE'"
              >
                Line Preparation
              </button>
              <button
                type="button"
                class="type-btn"
                :class="{ active: newLineType === 'ASSEMBLING' }"
                :disabled="selectedFactory === ''"
                @click="newLineType = 'ASSEMBLING'"
              >
                Assembling
              </button>
            </div>
            <button class="primary" :disabled="!canAddLine" @click="createLine">Tambah line</button>
          </div>
        </aside>

        <div class="loc-main">
        <!-- Integrasi API GCC: Mapping Line & Sync Otomatis -->
        <section v-if="selectedLine" class="panel">
          <div class="panel-head">
            <h2>
              Sync API GCC
              <span class="muted">· {{ gccMapping ? `${gccMapping.gcc_line_label} (ID ${gccMapping.gcc_line_id})` : 'belum di-mapping' }}</span>
            </h2>
            <div class="type-toggle compact">
              <span class="muted">Jenis:</span>
              <button
                type="button"
                class="type-btn"
                :class="{ active: selectedLine.line_type === 'OFFLINE' }"
                @click="setLineType('OFFLINE')"
              >
                Line Preparation
              </button>
              <button
                type="button"
                class="type-btn"
                :class="{ active: selectedLine.line_type === 'ASSEMBLING' }"
                @click="setLineType('ASSEMBLING')"
              >
                Assembling
              </button>
              <button
                type="button"
                class="type-btn"
                style="border-color: #c84b4b; color: #ff8e8e"
                :disabled="busy"
                @click="deleteSelectedLine"
              >
                Hapus line
              </button>
            </div>
          </div>

          <div class="tools" style="margin-bottom: 8px; flex-wrap: wrap">
            <strong v-if="gccSub">{{ gccSub }}</strong>
            <button type="button" :disabled="gccBusy || !gccSub" @click="loadGccLineOptions" title="Refresh daftar line">
              Refresh Line GCC
            </button>
            <select v-model.number="gccSelectedId" style="min-width: 170px">
              <option :value="0">-- Pilih Line GCC --</option>
              <option v-if="gccMapping && !gccLineOptions.some((x) => x.id === gccMapping.gcc_line_id)" :value="gccMapping.gcc_line_id">
                {{ gccMapping.gcc_line_label }} (ID {{ gccMapping.gcc_line_id }})
              </option>
              <option v-for="g in gccLineOptions" :key="g.id" :value="g.id">
                {{ g.label }} (ID {{ g.id }})
              </option>
            </select>
            <button type="button" :disabled="gccBusy || !gccSelectedId" @click="saveGccMapping">Simpan Mapping</button>
          </div>

          <div class="tools" style="flex-wrap: wrap">
            <select v-model="gccSelectedWo" :disabled="gccBusy || !gccMapping || !gccWoOptions.length" style="min-width: 260px">
              <option value="" disabled>
                {{ !gccMapping ? 'Simpan mapping line GCC dulu' : gccWoOptions.length ? 'Pilih WO dari API GCC…' : 'Tidak ada WO aktif hari ini di GCC' }}
              </option>
              <option v-for="w in gccWoOptions" :key="w.wo_no" :value="w.wo_no">
                WO {{ w.wo_no }} · {{ w.style || '-' }} · {{ w.buyer_name || '-' }}
              </option>
            </select>
            <button type="button" :disabled="gccBusy || !gccMapping" @click="loadGccWOs">Muat WO GCC</button>
            <button type="button" class="primary" :disabled="gccBusy || !gccMapping || !gccSelectedWo" @click="syncFromGcc">
              {{ gccBusy ? 'Menyinkronkan…' : 'Sync dari GCC' }}
            </button>
          </div>
          <p v-if="gccSyncInfo" class="muted" style="margin: 8px 0 0">{{ gccSyncInfo }}</p>
        </section>

        <!-- Langkah 3: operator + proses -->
        <section class="panel">
          <div class="panel-head-row" style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;margin-bottom:10px;">
            <h2 style="margin:0;">
              3. Operator &amp; proses
              <span class="muted">· {{ selectedLine ? lineLabel() : 'pilih line' }}</span>
            </h2>
            <div style="display:flex;gap:8px;align-items:center;">
              <button type="button" :disabled="busy || !selectedLine" @click="exportExcel">
                Export Excel
              </button>
              <button type="button" class="primary" :disabled="busy || !selectedLine" @click="triggerImport">
                Import Excel
              </button>
              <input
                ref="fileInputRef"
                type="file"
                accept=".xlsx,.xls,.csv"
                style="display:none"
                @change="handleImportFile"
              />
            </div>
          </div>

          <div v-if="importErrors.length" class="notice err" style="margin-bottom:10px;">
            <b>Catatan import ({{ importErrors.length }}):</b>
            <ul style="margin:4px 0 0 18px;padding:0;">
              <li v-for="(err, idx) in importErrors.slice(0, 10)" :key="idx">{{ err }}</li>
              <li v-if="importErrors.length > 10">...dan {{ importErrors.length - 10 }} lainnya</li>
            </ul>
          </div>

          <div class="tablewrap loc-op-tablewrap">
            <table class="loc-op-table">
              <thead>
                <tr>
                  <th class="num">No</th>
                  <th>NIK</th>
                  <th>Nama</th>
                  <th>RFID</th>
                  <th>Line ID</th>
                  <th>Line Name</th>
                  <th>WO</th>
                  <th class="num">Proses ID</th>
                  <th>Proses Name</th>
                  <th>Mesin ID</th>
                  <th>Mesin Name</th>
                  <th>Mesin Proses ID</th>
                  <th class="num">Target/jam</th>
                  <th>Sejak (WIB)</th>
                  <th></th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(o, idx) in operators" :key="o.nik">
                  <td class="num">{{ idx + 1 }}</td>
                  <td>{{ o.nik }}</td>
                  <td>{{ o.nama }}</td>
                  <td>
                    <span v-if="o.rfid_no" style="color: #8ee0b5">{{ o.rfid_no }}</span>
                    <span v-else style="color: #ff8e8e">Belum ada RFID</span>
                  </td>
                  <td class="num">
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'gid-' + p.smv_process_id">{{ p.gcc_line_id || gccMapping?.gcc_line_id || '-' }}</div>
                    </div>
                    <span v-else>{{ gccMapping?.gcc_line_id || '-' }}</span>
                  </td>
                  <td>
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'gl-' + p.smv_process_id">{{ gccMapping?.gcc_line_label || '-' }}</div>
                    </div>
                    <span v-else>{{ gccMapping?.gcc_line_label || '-' }}</span>
                  </td>
                  <td>
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'wo-' + p.smv_process_id">{{ p.wo_no || '-' }}</div>
                    </div>
                    <span v-else class="muted">-</span>
                  </td>
                  <td class="num">
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'pid-' + p.smv_process_id">{{ p.smv_process_id || '-' }}</div>
                    </div>
                    <span v-else class="muted">-</span>
                  </td>
                  <td>
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'pn-' + p.smv_process_id">{{ p.nama_proses || '-' }}</div>
                    </div>
                    <span v-else class="muted">Belum sync GCC</span>
                  </td>
                  <td>
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'mid-' + p.smv_process_id">{{ p.machine_id || '-' }}</div>
                    </div>
                    <span v-else>-</span>
                  </td>
                  <td>
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'mn-' + p.smv_process_id">{{ p.mesin || '-' }}</div>
                    </div>
                    <span v-else>-</span>
                  </td>
                  <td>
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'mp-' + p.smv_process_id">{{ p.machine_process_id || '-' }}</div>
                    </div>
                    <span v-else>-</span>
                  </td>
                  <td class="num">
                    <div v-if="opProcesses(o).length" class="proc-meta-stack">
                      <div v-for="p in opProcesses(o)" :key="'t-' + p.smv_process_id">{{ fmtCeil(p.target_per_hour) }}</div>
                    </div>
                    <span v-else>-</span>
                  </td>
                  <td>{{ o.since_wib }}</td>
                  <td class="actions">
                    <button :disabled="busy" @click="removeOperator(o)">Lepas</button>
                  </td>
                </tr>
                <tr v-if="!operators.length">
                  <td colspan="15" class="muted">Belum ada operator di line ini.</td>
                </tr>
              </tbody>
            </table>
          </div>

          <h2>Tambah operator dari data karyawan</h2>
          <div class="tools">
            <input
              v-model="searchText"
              :disabled="!selectedLine"
              placeholder="Ketik nama atau NIK (min. 2 huruf)"
              class="wide"
              @input="runSearch"
            />
          </div>
          <div class="results">
            <div v-for="e in results" :key="e.nik" class="result-row">
              <div>
                <b>{{ e.nama }}</b>
                <small> · NIK {{ e.nik }}<span v-if="e.bagian"> · {{ e.bagian }}</span></small>
              </div>
              <button
                class="primary"
                :disabled="busy || !selectedLine || isInSelectedLine(e.nik)"
                @click="addOperator(e)"
              >
                {{ isInSelectedLine(e.nik) ? 'Sudah di line ini' : 'Tambah' }}
              </button>
            </div>
            <p v-if="searchText.trim().length >= 2 && !results.length" class="muted">Karyawan tidak ditemukan.</p>
          </div>
        </section>
        </div>
      </div>
    </template>
  </main>
</template>
