import { createApp } from 'vue'
import App from './App.vue'
import './styles/theme.css'

// 全局禁用浏览器原生右键菜单，但保留输入框与显式可选文字区域的复制/粘贴菜单
document.addEventListener('contextmenu', (e) => {
  const target = e.target as HTMLElement | null
  if (target?.closest('input, textarea, [contenteditable="true"]')) {
    return
  }
  if (target?.closest('.selectable-text') && window.getSelection()?.toString()) {
    return
  }
  e.preventDefault()
})

createApp(App).mount('#app')
