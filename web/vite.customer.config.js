import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { resolve } from 'node:path'

export default defineConfig({
  base: '/app/',
  plugins: [react()],
  build: {
    outDir: 'dist/customer',
    emptyOutDir: false,
    rollupOptions: { input: resolve(__dirname, 'customer.html') }
  }
})
