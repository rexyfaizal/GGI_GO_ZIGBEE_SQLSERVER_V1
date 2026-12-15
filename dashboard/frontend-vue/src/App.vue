<script setup>
import { ref } from 'vue';
import DashboardView from './views/DashboardView.vue';
import LocationView from './views/LocationView.vue';
import RfidView from './views/RfidView.vue';

const tab = ref('dashboard');
</script>

<template>
  <header>
    <div>
      <h1>GISTEX / SEWING CONTROL</h1>
      <small>Live dashboard dari SQL</small>
    </div>
    <nav class="tabs">
      <button :class="{ active: tab === 'dashboard' }" @click="tab = 'dashboard'">Dashboard</button>
      <button :class="{ active: tab === 'location' }" @click="tab = 'location'">Location</button>
      <button :class="{ active: tab === 'rfid' }" @click="tab = 'rfid'">Daftar RFID</button>
    </nav>
  </header>

  <DashboardView v-if="tab === 'dashboard'" />
  <LocationView v-else-if="tab === 'location'" />
  <RfidView v-else />
</template>
