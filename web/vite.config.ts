import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import path from 'node:path'
import { syncDistToWebassets } from './src/buildGate'

let output: string
export default defineConfig({
  plugins: [vue(), {
    name: 'csp-webassets',
    apply: 'build',
    configResolved(config) {
      output = path.resolve(config.root, config.build.outDir)
    },
    writeBundle() {
      syncDistToWebassets({
        srcDir: output,
        defaultTargetDir: path.resolve(__dirname, '../internal/webassets/dist'),
      })
    },
  }],
  resolve: { alias: { '@': path.resolve(__dirname, 'src') } },
  server: {
    proxy: Object.fromEntries(['/api', '/healthz', '/readyz'].map(p => [p, 'http://127.0.0.1:18080'])),
  },
  build: { outDir: 'dist', emptyOutDir: true },
  test: {
    include: ['src/**/*.test.ts', 'e2e/**/*.test.ts'],
    poolOptions: { forks: { execArgv: ['--no-experimental-webstorage'] } },
  },
})
