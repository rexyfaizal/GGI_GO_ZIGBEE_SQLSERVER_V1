<script setup>
defineProps({
  lines: { type: Array, default: () => [] },
});

const fmt = (n) => Number(n || 0).toLocaleString('id-ID');
const pct = (n) => `${Number(n || 0).toFixed(1)}%`;
const width = (n) => `${Math.min(100, Number(n || 0))}%`;
const typeText = (t) => (t === 'OFFLINE' ? 'Line Preparation' : t === 'ASSEMBLING' ? 'Assembling' : '');
const typeClass = (t) => (t === 'OFFLINE' ? 'lt-offline' : t === 'ASSEMBLING' ? 'lt-assembling' : '');
</script>

<template>
  <section class="lines">
    <div v-for="x in lines" :key="x.line" class="line">
      <div class="line-head">
        <strong>{{ x.line }}</strong>
        <span v-if="typeText(x.line_type)" class="lt-badge" :class="typeClass(x.line_type)">
          {{ typeText(x.line_type) }}
        </span>
      </div>
      <small v-if="x.wo_no">WO {{ x.wo_no }}</small>
      <div class="bar"><span :style="{ width: width(x.achievement_pct) }"></span></div>
      <div><b>{{ fmt(x.output_pcs) }}</b> / {{ fmt(x.target_pcs) }} pcs</div>
      <small>{{ pct(x.achievement_pct) }} · {{ fmt(x.operator_seen) }} operator</small>
    </div>
  </section>
</template>
