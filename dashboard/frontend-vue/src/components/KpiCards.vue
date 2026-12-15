<script setup>
import { computed } from 'vue';

const props = defineProps({
  summary: { type: Object, required: true },
});

const fmt = (n) => Number(n || 0).toLocaleString('id-ID');
const pct = (n) => `${Number(n || 0).toFixed(1)}%`;

const cards = computed(() => {
  const list = [
    { label: 'Output final', value: `${fmt(props.summary.output_final_pcs)} pcs` },
    { label: 'Target hari ini', value: `${fmt(props.summary.target_total_pcs)} pcs` },
    { label: 'Pencapaian', value: pct(props.summary.achievement_pct) },
    {
      label: 'Operator login',
      value: !props.summary.is_today
        ? '-'
        : props.summary.operator_registered
          ? `${fmt(props.summary.operator_login_now)} / ${fmt(props.summary.operator_registered)}`
          : fmt(props.summary.operator_login_now),
    },
  ];
  // Output yang belum bisa dipastikan operatornya (laporan terlambat / sesi berubah).
  if (Number(props.summary.output_review_pcs) > 0) {
    list.push({ label: 'Perlu review (belum dihitung)', value: `${fmt(props.summary.output_review_pcs)} pcs` });
  }
  return list;
});
</script>

<template>
  <section class="kpis">
    <div v-for="c in cards" :key="c.label" class="metric">
      <small>{{ c.label }}</small>
      <strong>{{ c.value }}</strong>
    </div>
  </section>
</template>
