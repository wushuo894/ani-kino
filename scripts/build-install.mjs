import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, renameSync, rmSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../', import.meta.url))
const applications = '/Applications'

// 读取应用标识，避免替换同名但属于其他程序的应用包。
function bundleIdentifier(bundle) {
  return execFileSync('/usr/libexec/PlistBuddy', [
    '-c', 'Print :CFBundleIdentifier', join(bundle, 'Contents', 'Info.plist'),
  ], { encoding: 'utf8' }).trim()
}

// 复用 MyGo 的本机构建流程，直接获取安装所需的 .app。
function buildBundle(config) {
  const arch = execFileSync('go', ['env', 'GOHOSTARCH'], { cwd: root, encoding: 'utf8' }).trim()
  execFileSync('go', ['tool', 'mygo', 'build', '-platform', `darwin/${arch}`, '-skip-dmg'], {
    cwd: root,
    stdio: 'inherit',
  })
  return resolve(root, config.out, `darwin-${arch}`, `${config.name}.app`)
}

// 先复制完整应用包，再在同一卷上替换。安装失败时恢复旧版本。
function installBundle(source, target, identifier) {
  if (existsSync(target) && bundleIdentifier(target) !== identifier) {
    throw new Error(`${target} 的应用标识与当前项目不一致`)
  }
  const staging = mkdtempSync(join(applications, '.anikino-install-'))
  const next = join(staging, 'next.app')
  const previous = join(staging, 'previous.app')
  let keepStaging = false

  try {
    execFileSync('/usr/bin/ditto', [source, next], { stdio: 'inherit' })
    if (bundleIdentifier(next) !== identifier) {
      throw new Error('构建产物的应用标识与当前项目不一致')
    }

    if (existsSync(target)) renameSync(target, previous)
    try {
      renameSync(next, target)
    } catch (error) {
      if (existsSync(previous)) {
        try {
          renameSync(previous, target)
        } catch {
          keepStaging = true
          throw new Error(`安装失败，原应用保留在 ${previous}`, { cause: error })
        }
      }
      throw error
    }
  } finally {
    if (!keepStaging) rmSync(staging, { recursive: true, force: true })
  }
}

try {
  if (process.platform !== 'darwin') {
    throw new Error('build:install 适用于 macOS')
  }
  const config = JSON.parse(readFileSync(join(root, 'mygo.json'), 'utf8'))
  const target = join(applications, `${config.name}.app`)
  installBundle(buildBundle(config), target, config.identifier)
  console.log(`已安装到 ${target}`)
} catch (error) {
  console.error(error.message)
  process.exitCode = 1
}
