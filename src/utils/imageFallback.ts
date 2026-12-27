/** 捕获不冒泡的图片事件，只改变展示状态，保留原地址及组件自己的错误处理。 */
export function installImageFallback() {
  document.addEventListener('error', (event) => {
    const image = event.target
    if (!(image instanceof HTMLImageElement)) return
    image.dataset.imageFailed = image.alt && !image.closest('[aria-hidden="true"]') ? 'visible' : 'decorative'
  }, true)

  document.addEventListener('load', (event) => {
    // Vue 复用图片元素时，新地址加载成功后清除上一次的失败状态。
    const image = event.target
    if (image instanceof HTMLImageElement) delete image.dataset.imageFailed
  }, true)
}
