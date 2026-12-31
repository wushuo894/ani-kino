import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [vue()],
  build: {
    rolldownOptions: {
      output: {
        // Vue 核心独立缓存，UI 与图标按实际引用拆分，避免首页引入设置和播放专用组件。
        codeSplitting: {
          groups: [
            {
              name: 'vendor-vue',
              test: /node_modules\/(vue|@vue|@vueuse)\//,
              priority: 30,
            },
          ],
        },
      },
    },
  },
  server: {
    host: '127.0.0.1',
    port: 5174,
    strictPort: true,
  },
})
