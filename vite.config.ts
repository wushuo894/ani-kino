import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [vue()],
  build: {
    rolldownOptions: {
      output: {
        // 将框架与 UI 图标库拆分为独立长缓存 vendor chunk，降低首屏入口主包解析体积。
        codeSplitting: {
          groups: [
            {
              name: 'vendor-vue',
              test: /node_modules\/(vue|@vue|@vueuse)\//,
              priority: 30,
            },
            {
              name: 'vendor-icons',
              test: /node_modules\/@vicons\//,
              priority: 25,
            },
            {
              name: 'vendor-naive',
              test: /node_modules\/(naive-ui|vueuc|vooks|seemly|css-render|treemate|evtd|date-fns)\//,
              priority: 20,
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
