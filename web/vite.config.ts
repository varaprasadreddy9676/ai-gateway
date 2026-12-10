import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import tailwind from '@tailwindcss/vite'

export default defineConfig({ plugins: [react(), tailwind()], base: '/console/', build: { outDir: 'dist', emptyOutDir: true }, test: { environment: 'jsdom', include: ['src/**/*.test.ts', 'src/**/*.test.tsx'] } })
