<script setup>
defineProps({
  modelValue: { type: String, default: '' },
  options: { type: Array, default: () => [] },
});
defineEmits(['update:modelValue']);
</script>

<template>
  <label for="lineSelect">Line</label>
  <select id="lineSelect" :value="modelValue" @change="$emit('update:modelValue', $event.target.value)">
    <option value="">Semua line</option>
    <option v-for="o in options" :key="o" :value="o">{{ o }}</option>
  </select>
</template>
