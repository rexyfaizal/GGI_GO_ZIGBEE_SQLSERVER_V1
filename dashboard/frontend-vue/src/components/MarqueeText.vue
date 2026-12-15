<script setup>
import { computed } from 'vue';

const props = defineProps({
  text: { type: String, default: '' },
  threshold: { type: Number, default: 24 }, // di atas jumlah karakter ini -> teks berjalan
});

const isLong = computed(() => props.text.length > props.threshold);
</script>

<template>
  <span class="marquee" :class="{ 'is-scroll': isLong }" :title="text">
    <span class="marquee-track">
      <span class="marquee-item">{{ text }}</span>
      <span v-if="isLong" class="marquee-item" aria-hidden="true">{{ text }}</span>
    </span>
  </span>
</template>
