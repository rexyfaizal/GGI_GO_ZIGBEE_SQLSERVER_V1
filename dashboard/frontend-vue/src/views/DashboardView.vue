<script setup>
import { ref, watch, onMounted, onBeforeUnmount, computed } from 'vue';
import KpiCards from '../components/KpiCards.vue';
import LineCards from '../components/LineCards.vue';
import LineFilter from '../components/LineFilter.vue';
import MachineGrid from '../components/MachineGrid.vue';
import MachineTable from '../components/MachineTable.vue';
import { fetchSummary, fetchLines, fetchMachines, API_BASE } from '../api.js';

const REFRESH_MS = Math.max(2, Number(import.meta.env.VITE_REFRESH_SECONDS || 5)) * 1000;

function todayWIB() {
  const wib = new Date(Date.now() + 7 * 3600 * 1000);
  return wib.toISOString().slice(0, 10);
}

const BRANCHES = ['GM1', 'GM2', 'GM3'];
const date = ref(todayWIB());
const selectedLine = ref('');
const selectedBranch = ref(''); // '' | 'GM1' | 'GM2' | 'GM3'
const viewMode = ref('card'); // 'card' (Monitoring mesin) | 'table' (Detail tabel)
const selectedLineType = ref(''); // '' | 'OFFLINE' | 'ASSEMBLING'
const summary = ref(null);
const lines = ref([]);
const machines = ref([]);
const error = ref('');
const loading = ref(false);
const lastUpdate = ref('');
let timer = null;

function matchBranch(item, branch) {
  if (!branch) return true;
  if (item.factory) return item.factory === branch;
  return String(item.line || '').startsWith(branch + ' ');
}

const filteredLines = computed(() =>
  lines.value.filter(
    (x) =>
      matchBranch(x, selectedBranch.value) &&
      (!selectedLineType.value || x.line_type === selectedLineType.value),
  ),
);
const lineOptions = computed(() => filteredLines.value.map((x) => x.line));
const filteredMachines = computed(() =>
  machines.value.filter(
    (x) =>
      matchBranch(x, selectedBranch.value) &&
      (!selectedLineType.value || x.line_type === selectedLineType.value),
  ),
);

watch([selectedBranch, selectedLineType], () => {
  if (selectedLine.value && !lineOptions.value.includes(selectedLine.value)) {
    selectedLine.value = '';
  }
});

async function reload() {
  loading.value = true;
  try {
    const [s, l, m] = await Promise.all([
      fetchSummary(date.value),
      fetchLines(date.value),
      fetchMachines(date.value, selectedLine.value),
    ]);
    summary.value = s;
    lines.value = l.items || [];
    machines.value = m.items || [];
    error.value = '';
    lastUpdate.value = new Date().toLocaleTimeString('id-ID');
  } catch (err) {
    error.value = `Gagal load dashboard: ${err.message}. Pastikan backend jalan di ${API_BASE}`;
  } finally {
    loading.value = false;
  }
}

watch([date, selectedLine], () => reload());

onMounted(() => {
  reload();
  timer = setInterval(reload, REFRESH_MS);
});

onBeforeUnmount(() => clearInterval(timer));
</script>

<template>
  <main>
    <div class="tools bar-top">
      <label for="dateInput">Tanggal</label>
      <input id="dateInput" v-model="date" type="date" />
      <div class="filter-pills">
        <button
          type="button"
          class="pill-btn"
          :class="{ active: selectedLineType === '' }"
          @click="selectedLineType = ''"
        >
          Semua
        </button>
        <button
          type="button"
          class="pill-btn"
          :class="{ active: selectedLineType === 'OFFLINE' }"
          @click="selectedLineType = 'OFFLINE'"
        >
          Line Preparation
        </button>
        <button
          type="button"
          class="pill-btn"
          :class="{ active: selectedLineType === 'ASSEMBLING' }"
          @click="selectedLineType = 'ASSEMBLING'"
        >
          Assembling
        </button>
      </div>
      <span class="muted">
        {{ loading ? 'memuat…' : 'update ' + lastUpdate }} · auto-refresh {{ REFRESH_MS / 1000 }} dtk
      </span>
    </div>

    <p v-if="error" class="error">{{ error }}</p>

    <KpiCards v-if="summary" :summary="summary" />

    <h2>Line performance</h2>
    <LineCards :lines="filteredLines" />

    <h2>Mesin / Operator</h2>
    <section class="panel">
      <div class="tools">
        <div class="filter-pills">
          <button
            type="button"
            class="pill-btn"
            :class="{ active: selectedBranch === '' }"
            @click="selectedBranch = ''"
          >
            Semua Branch
          </button>
          <button
            v-for="b in BRANCHES"
            :key="b"
            type="button"
            class="pill-btn"
            :class="{ active: selectedBranch === b }"
            @click="selectedBranch = b"
          >
            {{ b }}
          </button>
        </div>
        <LineFilter v-model="selectedLine" :options="lineOptions" />
        <div class="filter-pills view-toggle">
          <button
            type="button"
            class="pill-btn"
            :class="{ active: viewMode === 'card' }"
            @click="viewMode = 'card'"
          >
            Monitoring mesin
          </button>
          <button
            type="button"
            class="pill-btn"
            :class="{ active: viewMode === 'table' }"
            @click="viewMode = 'table'"
          >
            Detail tabel
          </button>
        </div>
      </div>
      <MachineGrid v-if="viewMode === 'card'" :items="filteredMachines" />
      <MachineTable v-else :items="filteredMachines" :date="date" />
    </section>
  </main>
</template>
