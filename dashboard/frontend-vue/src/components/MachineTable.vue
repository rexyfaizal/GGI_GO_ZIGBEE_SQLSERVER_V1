<script setup>
import { computed, ref } from 'vue';
import * as XLSX from 'xlsx';

const props = defineProps({
  items: { type: Array, default: () => [] },
  date: { type: String, default: '' },
});

const search = ref('');
const statusFilter = ref('');
const STATUS_OPTIONS = ['On target', 'Behind target', 'Critical', 'Unassigned'];

const fmt = (n) => Number(n || 0).toLocaleString('id-ID');
const dash = (v) => (v === undefined || v === null || v === '' ? '-' : v);
const fmtTph = (v) => {
  const n = Number(v);
  if (!Number.isFinite(n) || n <= 0) return '-';
  return n.toFixed(1);
};

function statusClass(status) {
  if (status === 'On target') return 'st-green';
  if (status === 'Behind target') return 'st-amber';
  if (status === 'Critical') return 'st-red';
  return 'st-gray';
}

const rows = computed(() => {
  const q = search.value.trim().toLowerCase();
  return props.items.filter((x) => {
    if (statusFilter.value && x.status !== statusFilter.value) return false;
    if (!q) return true;
    return [x.id, x.line, x.mesin, x.nik, x.name, x.process, x.wo_no, x.style]
      .some((v) => String(v || '').toLowerCase().includes(q));
  });
});

function exportExcel() {
  const data = rows.value.map((x) => ({
    'Machine ID': x.id,
    Line: x.line,
    'Nama Mesin': x.mesin || '',
    NIK: x.nik || '',
    Operator: x.name || '',
    WO: x.wo_no || '',
    Style: x.style || '',
    Proses: x.process || '',
    'Proses ID': Number(x.process_id || 0) || '',
    Output: Number(x.output_pcs || 0),
    Target: Number(x.target_pcs || 0),
    'Target/jam': Number(x.target_per_hour || 0),
    Status: x.status || '',
  }));
  const ws = XLSX.utils.json_to_sheet(data);
  const wb = XLSX.utils.book_new();
  XLSX.utils.book_append_sheet(wb, ws, 'Detail Mesin');
  XLSX.writeFile(wb, `detail_mesin_${props.date || 'data'}.xlsx`);
}
</script>

<template>
  <div class="detail-table-box">
    <div class="tools detail-tools">
      <input
        v-model="search"
        type="search"
        class="wide"
        placeholder="Cari ID, line, nama mesin, NIK, operator, proses, WO..."
      />
      <select v-model="statusFilter">
        <option value="">Semua status</option>
        <option v-for="s in STATUS_OPTIONS" :key="s" :value="s">{{ s }}</option>
      </select>
      <button type="button" :disabled="!rows.length" @click="exportExcel">Export Excel</button>
      <span class="muted">{{ fmt(rows.length) }} / {{ fmt(items.length) }} baris</span>
    </div>

    <div class="tablewrap detail-table-wrap">
      <table class="detail-table">
        <thead>
          <tr>
            <th>Machine ID</th>
            <th>Line</th>
            <th>Nama Mesin</th>
            <th>NIK</th>
            <th>Operator</th>
            <th>WO</th>
            <th>Style</th>
            <th>Proses</th>
            <th class="num">Proses ID</th>
            <th class="num">Output</th>
            <th class="num">Target</th>
            <th class="num">Target/jam</th>
            <th>Status</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="x in rows" :key="x.id">
            <td>{{ x.id }}</td>
            <td>{{ x.line }}</td>
            <td>{{ dash(x.mesin) }}</td>
            <td>{{ dash(x.nik) }}</td>
            <td>{{ dash(x.name) }}</td>
            <td>{{ dash(x.wo_no) }}</td>
            <td>{{ dash(x.style) }}</td>
            <td>{{ dash(x.process) }}</td>
            <td class="num">{{ Number(x.process_id) > 0 ? x.process_id : '-' }}</td>
            <td class="num"><b>{{ fmt(x.output_pcs) }}</b></td>
            <td class="num">{{ fmt(x.target_pcs) }}</td>
            <td class="num">{{ fmtTph(x.target_per_hour) }}</td>
            <td>
              <span class="status-pill" :class="statusClass(x.status)">{{ x.status || 'Unassigned' }}</span>
            </td>
          </tr>
          <tr v-if="!rows.length">
            <td colspan="13" class="muted">Tidak ada data yang cocok dengan filter.</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
