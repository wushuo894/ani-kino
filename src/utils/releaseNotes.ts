import MarkdownIt from 'markdown-it'

// 更新日志只允许网络链接和 AniKino 深链接。
export function isReleaseNotesLink(url: string): boolean {
  if (!/^(https?|anikino):\/\//i.test(url)) return false
  try {
    return Boolean(new URL(url).hostname)
  } catch {
    return false
  }
}

const markdown = new MarkdownIt({ html: false, linkify: true, breaks: true })
markdown.validateLink = isReleaseNotesLink
markdown.linkify
  .add('anikino:', {
    // 深链接的主机是应用指令，允许没有域名后缀的地址。
    validate: (text, pos) => (
      /^\/\/[^\s<>()，。；：！？、）]+/.exec(text.slice(pos))?.[0].replace(/[.,;:!?]+$/, '').length ?? 0
    ),
  })
  .set({ fuzzyLink: false, fuzzyEmail: false })

// 更新日志里的图片仅显示替代文字，打开弹窗时不会请求第三方图片。
markdown.renderer.rules.image = (tokens, index, options, env, renderer) => (
  markdown.utils.escapeHtml(renderer.renderInlineAsText(tokens[index].children ?? [], options, env))
)

// markdown-it 负责转义正文和生成语义化结构。
export function renderReleaseNotes(source: string): string {
  return markdown.render(source)
}
