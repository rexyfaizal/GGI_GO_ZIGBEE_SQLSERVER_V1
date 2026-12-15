import { defineConfig } from 'vite';
import vue from '@vitejs/plugin-vue';

export default defineConfig({
  plugins: [vue()],
  server: {
    port: 5195,
    strictPort: true,
    host: '0.0.0.0',
  },
});
