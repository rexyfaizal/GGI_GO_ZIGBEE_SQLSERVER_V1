<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue';
import MarqueeText from './MarqueeText.vue';

const props = defineProps({
  items: { type: Array, default: () => [] },
});

const selectedKey = ref(null);
const expanded = ref({});
const showTphBreak = ref(false);

const fmt = (n) => Number(n || 0).toLocaleString('id-ID');
const pct = (n) => `${Number(n || 0).toFixed(1)}%`;
const width = (n) => `${Math.min(100, Number(n || 0))}%`;
const fmtTph = (v) => {
  const n = Number(v);
  if (!Number.isFinite(n) || n <= 0) return '-';
  return `${n.toFixed(1)}/j`;
};
const fmtProcId = (v) => {
  const n = Number(v);
  if (!Number.isFinite(n) || n <= 0) return '-';
  return String(n);
};

// Warna kartu = status login (hari ini). Tanggal lampau: login tidak diketahui -> netral.
function loginClass(login) {
  if (login === 'Login') return 'green';
  if (login === 'Offline') return 'amber';
  if (login === 'No login') return 'red';
  return 'gray';
}

const loginText = (login) =>
  login === 'Login' ? 'Login' : login === 'Offline' ? 'Alat offline' : login === 'No login' ? 'Belum login' : '';
const typeText = (t) => (t === 'OFFLINE' ? 'Line Preparation' : t === 'ASSEMBLING' ? 'Assembling' : '');
const typeClass = (t) => (t === 'OFFLINE' ? 'lt-offline' : t === 'ASSEMBLING' ? 'lt-assembling' : '');

function statusClass(status) {
  if (status === 'On target') return 'st-green';
  if (status === 'Behind target') return 'st-amber';
  if (status === 'Critical') return 'st-red';
  return 'st-gray';
}

function calcStatus(out, target, hasProcess) {
  if (!hasProcess) return 'Unassigned';
  if (target <= 0) return 'Critical';
  const ratio = (out / target) * 100;
  if (ratio >= 100) return 'On target';
  if (ratio >= 75) return 'Behind target';
  return 'Critical';
}

const grouped = computed(() => {
  const byKey = new Map();
  const list = [];
  for (const x of props.items) {
    const key = x.nik ? `${x.nik}|${x.line}` : x.id;
    let g = byKey.get(key);
    if (!g) {
      g = {
        key,
        id: x.id,
        nik: x.nik,
        name: x.name,
        line: x.line,
        line_type: x.line_type,
        wo_no: x.wo_no,
        login: x.login,
        mesin: x.mesin || '',
        output_pcs: 0,
        target_pcs: 0,
        target_per_hour: 0,
        entries: [],
      };
      byKey.set(key, g);
      list.push(g);
    }
    g.output_pcs += Number(x.output_pcs || 0);
    g.target_pcs += Number(x.target_pcs || 0);
    g.target_per_hour += Number(x.target_per_hour || 0);
    if (!g.wo_no && x.wo_no) g.wo_no = x.wo_no;
    if (!g.mesin && x.mesin) g.mesin = x.mesin;
    if (x.login === 'Login') g.login = 'Login';
    else if (x.login === 'Offline' && g.login !== 'Login') g.login = 'Offline';
    g.entries.push(x);
  }
  for (const g of list) {
    if (g.entries.length === 1) {
      g.achievement_pct = g.entries[0].achievement_pct;
      g.status = g.entries[0].status;
    } else {
      g.achievement_pct = g.target_pcs > 0 ? (g.output_pcs / g.target_pcs) * 100 : 0;
      g.status = calcStatus(
        g.output_pcs,
        g.target_pcs,
        g.entries.some((e) => e.process),
      );
    }
  }
  return list;
});

const selectedCard = computed(() =>
  selectedKey.value ? grouped.value.find((g) => g.key === selectedKey.value) || null : null,
);

function openDetail(key) {
  selectedKey.value = key;
  showTphBreak.value = false;
}

function toggleTphBreak() {
  showTphBreak.value = !showTphBreak.value;
}

function toggleExpand(key) {
  expanded.value[key] = !expanded.value[key];
}

// Label proses: "Nama · Mesin · proses ID xxx"
const procLabel = (p) => {
  let s = p.process || 'Belum ada proses';
  if (p.mesin) s += ` · ${p.mesin}`;
  const pid = fmtProcId(p.process_id);
  if (pid !== '-') s += ` · proses ID ${pid}`;
  return s;
};

function closeDetail() {
  selectedKey.value = null;
  showTphBreak.value = false;
}

function onKeydown(e) {
  if (e.key === 'Escape') closeDetail();
}

onMounted(() => window.addEventListener('keydown', onKeydown));
onUnmounted(() => window.removeEventListener('keydown', onKeydown));
</script>

<template>
  <div class="machines compact-grid">
    <article
      v-for="x in grouped"
      :key="x.key"
      class="machine machine-compact"
      :class="loginClass(x.login)"
      @click="openDetail(x.key)"
    >
      <div class="compact-top">
        <small class="compact-head">
          {{ x.line }}<template v-if="x.mesin"> · {{ x.mesin }}</template>
        </small>
        <span v-if="x.login" class="status-dot" :class="loginClass(x.login)" :title="loginText(x.login)"></span>
      </div>
      <strong class="compact-out">{{ fmt(x.output_pcs) }}</strong>
      <div class="compact-meta">
        <div class="machine-name-row">
          <div class="compact-name">{{ x.name || '-' }}</div>
          <button
            v-if="x.entries.length > 1"
            type="button"
            class="multi-proc-btn"
            @click.stop="toggleExpand(x.key)"
          >
            {{ x.entries.length }} proses {{ expanded[x.key] ? '▴' : '▾' }}
          </button>
        </div>
        <small class="compact-sub">{{ x.nik || x.id }}</small>
        <div v-if="x.entries.length === 1" class="compact-proc">
          <MarqueeText :text="procLabel(x.entries[0] || {})" />
        </div>
        <div v-else-if="expanded[x.key]" class="multi-proc-list" @click.stop>
          <div v-for="p in x.entries" :key="p.id" class="multi-proc-item">
            <div class="multi-proc-title">
              <MarqueeText :text="procLabel(p)" />
            </div>
            <small>
              <b>{{ fmt(p.output_pcs) }}</b> / {{ fmt(p.target_pcs) }} pcs ({{ pct(p.achievement_pct) }})
            </small>
          </div>
        </div>
      </div>
    </article>
    <p v-if="grouped.length === 0" class="muted">Belum ada data untuk tanggal / line ini.</p>
  </div>

  <!-- Modal detail saat kartu diklik -->
  <div v-if="selectedCard" class="detail-backdrop" @click.self="closeDetail">
    <div class="detail-modal" :class="loginClass(selectedCard.login)">
      <div class="detail-head">
        <div>
          <div class="detail-title">{{ selectedCard.name || '-' }}</div>
          <small class="muted">
            NIK {{ selectedCard.nik || '-' }} · {{ selectedCard.line }}
            <span
              v-if="typeText(selectedCard.line_type)"
              class="lt-badge"
              :class="typeClass(selectedCard.line_type)"
            >
              {{ typeText(selectedCard.line_type) }}
            </span>
          </small>
        </div>
        <div style="display: flex; align-items: center; gap: 8px;">
          <span v-if="loginText(selectedCard.login)" class="login-badge" :class="loginClass(selectedCard.login)">
            ● {{ loginText(selectedCard.login) }}
          </span>
          <button type="button" class="detail-close" @click="closeDetail">✕</button>
        </div>
      </div>

      <div class="detail-summary">
        <div>
          <small class="muted">Total Output</small>
          <div class="detail-big">{{ fmt(selectedCard.output_pcs) }} <span>pcs</span></div>
        </div>
        <div>
          <small class="muted">Target hari</small>
          <div class="detail-val">{{ fmt(selectedCard.target_pcs) }} pcs</div>
        </div>
        <button
          type="button"
          class="detail-tph"
          :class="{ open: showTphBreak }"
          :title="selectedCard.entries.length > 1 ? 'Klik untuk rincian target/jam per proses' : ''"
          :disabled="selectedCard.entries.length <= 1"
          @click.stop="toggleTphBreak"
        >
          <small class="muted">Target/jam {{ selectedCard.entries.length > 1 ? (showTphBreak ? '▴' : '▾') : '' }}</small>
          <div class="detail-val">{{ fmtTph(selectedCard.target_per_hour) }}</div>
        </button>
        <div v-if="selectedCard.wo_no">
          <small class="muted">WO</small>
          <div class="detail-val">{{ selectedCard.wo_no }}</div>
        </div>
      </div>

      <div v-if="showTphBreak && selectedCard.entries.length > 1" class="tph-break" @click.stop>
        <div class="tph-break-head">Rincian Target/jam</div>
        <div v-for="p in selectedCard.entries" :key="'tph-' + p.id" class="tph-break-row">
          <span class="tph-break-name">{{ p.process || 'Proses' }}<template v-if="fmtProcId(p.process_id) !== '-'"> · {{ fmtProcId(p.process_id) }}</template></span>
          <b>{{ fmtTph(p.target_per_hour) }}</b>
        </div>
        <div class="tph-break-row total">
          <span>Total</span>
          <b>{{ fmtTph(selectedCard.target_per_hour) }}</b>
        </div>
      </div>

      <div class="mini-bar" style="margin: 10px 0 6px;">
        <span :class="statusClass(selectedCard.status)" :style="{ width: width(selectedCard.achievement_pct) }"></span>
      </div>
      <small>
        <span class="status-pill" :class="statusClass(selectedCard.status)">{{ selectedCard.status }}</span>
        {{ pct(selectedCard.achievement_pct) }} dari {{ fmt(selectedCard.target_pcs) }} pcs
      </small>

      <div class="detail-procs">
        <div class="detail-procs-head">Rincian Proses ({{ selectedCard.entries.length }})</div>
        <div v-for="p in selectedCard.entries" :key="p.id" class="multi-proc-item">
          <div class="multi-proc-title">
            {{ p.process || 'Belum ada proses' }}<template v-if="p.mesin"> · {{ p.mesin }}</template>
          </div>
          <small>
            proses ID {{ fmtProcId(p.process_id) }}
            · <b>{{ fmt(p.output_pcs) }}</b> / {{ fmt(p.target_pcs) }} pcs ({{ pct(p.achievement_pct) }})
          </small>
        </div>
      </div>
    </div>
  </div>
</template>
