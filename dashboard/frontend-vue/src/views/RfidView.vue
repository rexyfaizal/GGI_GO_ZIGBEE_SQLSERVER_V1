<script setup>
import { nextTick, onMounted, ref } from 'vue';
import * as api from '../api.js';

const query = ref('');
const items = ref([]);
const loading = ref(false);
const busy = ref(false);
const notice = ref({ text: '', err: false });

const editing = ref(null); // { nik, nama, rfid_no }
const scanInput = ref('');
const scanEl = ref(null);

function notify(text, err = false) {
  notice.value = { text, err };
}

let searchTimer = null;
function onSearchInput() {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(loadEmployees, 250);
}

async function loadEmployees() {
  loading.value = true;
  try {
    const r = await api.rfidEmployees(query.value.trim());
    items.value = r.items || [];
  } catch (e) {
    notify(e.message || 'Gagal memuat data karyawan', true);
  } finally {
    loading.value = false;
  }
}

async function openScan(emp) {
  editing.value = emp;
  scanInput.value = '';
  await nextTick();
  scanEl.value?.focus();
}

function cancelScan() {
  editing.value = null;
  scanInput.value = '';
}

async function submitScan() {
  if (!editing.value) return;
  const rfid = scanInput.value.trim();
  if (!rfid) return notify('Tap kartu RFID atau ketik nomor RFID dulu.', true);
  busy.value = true;
  try {
    await api.rfidAssign(editing.value.nik, rfid);
    notify(`RFID ${rfid} berhasil disimpan untuk ${editing.value.nama} (${editing.value.nik}).`);
    editing.value = null;
    scanInput.value = '';
    await loadEmployees();
  } catch (e) {
    notify(e.message || 'Gagal menyimpan RFID', true);
    scanInput.value = '';
    await nextTick();
    scanEl.value?.focus();
  } finally {
    busy.value = false;
  }
}

async function clearRfid(emp) {
  if (!confirm(`Kosongkan nomor RFID milik ${emp.nama} (${emp.nik})?`)) return;
  busy.value = true;
  try {
    await api.rfidAssign(emp.nik, '');
    notify(`RFID milik ${emp.nama} (${emp.nik}) dikosongkan.`);
    await loadEmployees();
  } catch (e) {
    notify(e.message || 'Gagal mengosongkan RFID', true);
  } finally {
    busy.value = false;
  }
}

onMounted(loadEmployees);
</script>

<template>
  <main class="loc-page">
    <div v-if="notice.text" class="notice" :class="{ err: notice.err }" style="margin-bottom: 12px;">
      {{ notice.text }}
    </div>

    <!-- Panel scan aktif -->
    <section v-if="editing" class="panel" style="margin-bottom: 14px; border-color: #4e8a74;">
      <h2 style="margin-top: 0;">
        Scan Kartu RFID · {{ editing.nama }} ({{ editing.nik }})
      </h2>
      <p class="muted" style="margin: 4px 0 10px;">
        Tempelkan kartu ke USB RFID Reader (otomatis tersimpan) atau ketik nomor RFID lalu tekan Enter.
      </p>
      <form style="display: flex; gap: 8px; flex-wrap: wrap;" @submit.prevent="submitScan">
        <input
          ref="scanEl"
          v-model="scanInput"
          type="text"
          placeholder="Tap kartu RFID di sini..."
          :disabled="busy"
          style="flex: 1; min-width: 220px;"
        />
        <button type="submit" class="primary" :disabled="busy">Simpan</button>
        <button type="button" :disabled="busy" @click="cancelScan">Batal</button>
      </form>
    </section>

    <!-- Daftar karyawan dbo.employee -->
    <section class="panel">
      <div style="display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; margin-bottom: 10px;">
        <h2 style="margin: 0;">Daftar Kartu RFID Karyawan (dbo.employee)</h2>
        <input
          v-model="query"
          type="text"
          placeholder="Cari NIK, nama, atau nomor RFID..."
          style="min-width: 260px;"
          @input="onSearchInput"
        />
      </div>

      <div class="tablewrap">
        <table>
          <thead>
            <tr>
              <th>NIK</th>
              <th>Nama</th>
              <th>Factory</th>
              <th>No. RFID</th>
              <th>Aksi</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="e in items" :key="e.nik">
              <td>{{ e.nik }}</td>
              <td>{{ e.nama }}</td>
              <td>{{ e.factory || '-' }}</td>
              <td>
                <span v-if="e.rfid_no" class="status-pill st-green">{{ e.rfid_no }}</span>
                <span v-else class="muted">Belum terdaftar</span>
              </td>
              <td style="display: flex; gap: 6px;">
                <button type="button" class="primary" :disabled="busy" @click="openScan(e)">
                  {{ e.rfid_no ? 'Ganti RFID' : 'Daftar RFID' }}
                </button>
                <button v-if="e.rfid_no" type="button" :disabled="busy" @click="clearRfid(e)">
                  Kosongkan
                </button>
              </td>
            </tr>
            <tr v-if="!loading && items.length === 0">
              <td colspan="5" class="muted">Karyawan tidak ditemukan.</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </main>
</template>
