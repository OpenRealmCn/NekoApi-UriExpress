import { readFileSync } from 'node:fs'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [
    react(),
    {
      name: 'include-font-licenses',
      generateBundle() {
        for (const name of ['noto-sans', 'noto-sans-sc', 'jetbrains-mono']) {
          this.emitFile({
            type: 'asset',
            name: `${name}-license.txt`,
            source: readFileSync(`node_modules/@fontsource-variable/${name}/LICENSE`, 'utf8'),
          })
        }
      },
    },
  ],
  server: { proxy: { '/api': 'http://127.0.0.1:8080' } },
})
