<script setup>
import { ref, computed, watch, nextTick, onBeforeUnmount } from 'vue';

const props = defineProps({
  processes: { type: Array, default: () => [] },
  modelValue: { type: Number, default: 0 },
  disabled: { type: Boolean, default: false },
  placeholder: { type: String, default: 'Cari proses…' },
});
const emit = defineEmits(['select']);

const MAX_RESULTS = 50;
const inputEl = ref(null);
const listEl = ref(null);
const open = ref(false);
const query = ref('');
const active = ref(0);
const pos = ref({});

const current = computed(() => props.processes.find((p) => p.id === props.modelValue) || null);
const lower = (s) => (s || '').toLowerCase();
const terms = computed(() => lower(query.value).split(/\s+/).filter(Boolean));

// Semua kata harus ada di nama proses / mesin (urutan bebas).
// Urutan hasil: nama diawali teks yang diketik, lalu nama mengandung teks utuh, lalu sisanya.
const matches = computed(() => {
  const words = terms.value;
  const q = lower(query.value).trim();
  const list = [];
  props.processes.forEach((p, i) => {
    const name = lower(p.nama_proses);
    const hay = `${name} ${lower(p.mesin)}`;
    if (!words.every((w) => hay.includes(w))) return;
    let rank = 2;
    if (q && name.startsWith(q)) rank = 0;
    else if (q && name.includes(q)) rank = 1;
    list.push({ p, rank, i });
  });
  list.sort((a, b) => a.rank - b.rank || a.i - b.i);
  return list.map((x) => x.p);
});
const results = computed(() => matches.value.slice(0, MAX_RESULTS));

// Potong teks jadi bagian cocok / tidak cocok untuk ditebalkan (tanpa v-html).
function parts(text) {
  const words = terms.value;
  if (!text || !words.length) return [{ text: text || '', hit: false }];
  const low = text.toLowerCase();
  const mark = new Array(text.length).fill(false);
  for (const w of words) {
    let i = low.indexOf(w);
    while (i !== -1) {
      for (let k = i; k < i + w.length; k++) mark[k] = true;
      i = low.indexOf(w, i + w.length);
    }
  }
  const out = [];
  for (let i = 0; i < text.length; i++) {
    const last = out[out.length - 1];
    if (last && last.hit === mark[i]) last.text += text[i];
    else out.push({ text: text[i], hit: mark[i] });
  }
  return out;
}

const fmt1 = (v) => (v === null || v === undefined ? '' : `${Number(v).toFixed(1)}/jam`);

// Daftar memakai position:fixed supaya tidak terpotong oleh tabel yang bisa di-scroll.
function place() {
  const r = inputEl.value?.getBoundingClientRect();
  if (!r) return;
  const width = Math.min(Math.max(r.width, 360), 560);
  const below = window.innerHeight - r.bottom;
  const up = below < 280 && r.top > below;
  const room = (up ? r.top : below) - 16;
  pos.value = {
    left: `${Math.max(8, Math.min(r.left, window.innerWidth - width - 8))}px`,
    width: `${width}px`,
    maxHeight: `${Math.max(160, Math.min(340, room))}px`,
    ...(up ? { bottom: `${window.innerHeight - r.top + 4}px` } : { top: `${r.bottom + 4}px` }),
  };
}

function openList() {
  if (props.disabled || open.value) return;
  open.value = true;
  query.value = '';
  active.value = 0;
  place();
  window.addEventListener('scroll', place, true);
  window.addEventListener('resize', place);
}

function closeList() {
  if (!open.value) return;
  open.value = false;
  query.value = '';
  window.removeEventListener('scroll', place, true);
  window.removeEventListener('resize', place);
}

function choose(p) {
  closeList();
  inputEl.value?.blur();
  if (p.id !== props.modelValue) emit('select', p.id);
}

function clear() {
  closeList();
  emit('select', 0);
}

function scrollActive() {
  nextTick(() => listEl.value?.children[active.value]?.scrollIntoView({ block: 'nearest' }));
}

function onKey(e) {
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    if (!open.value) return openList();
    const n = results.value.length;
    if (!n) return;
    active.value = (active.value + (e.key === 'ArrowDown' ? 1 : n - 1)) % n;
    scrollActive();
  } else if (e.key === 'Enter') {
    e.preventDefault();
    const p = results.value[active.value];
    if (open.value && p) choose(p);
  } else if (e.key === 'Escape') {
    closeList();
    inputEl.value?.blur();
  }
}

function onInput(e) {
  if (!open.value) openList();
  query.value = e.target.value;
}

watch(query, () => {
  active.value = 0;
  if (listEl.value) listEl.value.scrollTop = 0;
});
watch(
  () => props.disabled,
  (d) => d && closeList(),
);
onBeforeUnmount(closeList);
</script>

<template>
  <div class="pp" :class="{ disabled }">
    <input
      ref="inputEl"
      class="pp-input"
      :value="open ? query : current?.nama_proses || ''"
      :placeholder="open && current ? current.nama_proses : placeholder"
      :disabled="disabled"
      autocomplete="off"
      @focus="openList"
      @click="openList"
      @input="onInput"
      @keydown="onKey"
      @blur="closeList"
    />
    <button
      v-if="modelValue && !disabled"
      type="button"
      class="pp-clear"
      title="Kosongkan proses"
      @mousedown.prevent
      @click="clear"
    >
      ×
    </button>

    <Teleport to="body">
      <div v-if="open" class="pp-list" :style="pos" @mousedown.prevent>
        <div ref="listEl">
          <div
            v-for="(p, i) in results"
            :key="p.id"
            class="pp-item"
            :class="{ active: i === active, selected: p.id === modelValue }"
            @mouseenter="active = i"
            @click="choose(p)"
          >
            <div class="pp-name">
              <template v-for="(s, k) in parts(p.nama_proses)" :key="k">
                <b v-if="s.hit">{{ s.text }}</b><template v-else>{{ s.text }}</template>
              </template>
            </div>
            <small>
              <template v-for="(s, k) in parts(p.mesin || '-')" :key="k">
                <b v-if="s.hit">{{ s.text }}</b><template v-else>{{ s.text }}</template>
              </template>
              <template v-if="p.output_per_h != null"> · {{ fmt1(p.output_per_h) }}</template>
            </small>
          </div>
        </div>
        <p v-if="!results.length" class="pp-empty">Proses tidak ditemukan.</p>
        <p v-else-if="matches.length > results.length" class="pp-empty">
          {{ matches.length - results.length }} proses lain, ketik lebih spesifik.
        </p>
      </div>
    </Teleport>
  </div>
</template>
