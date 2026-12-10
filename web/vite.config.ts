import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import tailwind from '@tailwindcss/vite'

export default defineConfig({ plugins: [react(), tailwind()], base: '/console/', build: { outDir: 'dist', emptyOutDir: true }, server: { proxy: { '/admin': 'http://127.0.0.1:8080', '/v1': 'http://127.0.0.1:8080' } }, test: { environment: 'jsdom', include: ['src/**/*.test.ts', 'src/**/*.test.tsx'] } })
