package player

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// EnsureLuaScript 在运行时目录生成内置的 AniKino mpv Lua 扩展脚本：
// - F1~F4 实时切换 4 档画质/超分预设并弹出 OSD 提示
// - z / x 字幕时间轴 ±0.1s 微调
// - 自动识别 MKV 章节（OP/Opening/片头/ED/Ending/片尾）并跳过
func EnsureLuaScript(runtimeDir, shaderDir string, skipIntro bool) (string, error) {
	scriptDir := filepath.Join(runtimeDir, "scripts")
	if err := os.MkdirAll(scriptDir, 0o700); err != nil {
		return "", err
	}

	anime4kPaths := ResolveShaderPaths(shaderDir, ResolvePreset("anime4k"))
	sep := ":"
	if runtime.GOOS == "windows" {
		sep = ";"
	}
	escapedShaders := strings.ReplaceAll(strings.Join(anime4kPaths, sep), `\`, `\\`)
	skipFlag := "false"
	if skipIntro {
		skipFlag = "true"
	}

	luaSrc := fmt.Sprintf(`-- AniKino 内置 mpv 扩展脚本（由 AniKino 自动生成）
local mp = require 'mp'
local skip_intro_enabled = %s
local anime4k_shaders = "%s"

local function apply_preset(id)
  if id == "original" then
    mp.set_property("glsl-shaders", "")
    mp.set_property("deband", "no")
    mp.osd_message("AniKino 画质预设：原画直出", 2.2)
  elseif id == "enhance" then
    mp.set_property("glsl-shaders", "")
    mp.set_property("deband", "yes")
    mp.osd_message("AniKino 画质预设：轻度增强（去色带）", 2.2)
  elseif id == "anime4k" then
    mp.set_property("deband", "yes")
    mp.set_property("glsl-shaders", anime4k_shaders)
    if anime4k_shaders == "" then
      mp.osd_message("AniKino 画质预设：动漫超分（请先在设置页下载着色器）", 2.8)
    else
      mp.osd_message("AniKino 画质预设：动漫超分（Anime4K）", 2.2)
    end
  elseif id == "hdr" then
    mp.set_property("glsl-shaders", "")
    mp.set_property("deband", "yes")
    mp.set_property("tone-mapping", "spline")
    mp.set_property("tone-mapping-mode", "hybrid")
    mp.osd_message("AniKino 画质预设：影视 HDR 优化", 2.2)
  end
end

mp.add_key_binding("F1", "anikino-preset-original", function() apply_preset("original") end)
mp.add_key_binding("F2", "anikino-preset-enhance", function() apply_preset("enhance") end)
mp.add_key_binding("F3", "anikino-preset-anime4k", function() apply_preset("anime4k") end)
mp.add_key_binding("F4", "anikino-preset-hdr", function() apply_preset("hdr") end)

-- 字幕时间轴微调（z / x ±0.1s）
mp.add_key_binding("z", "anikino-sub-delay-minus", function()
  mp.command("add sub-delay -0.1")
  local d = mp.get_property_number("sub-delay", 0)
  mp.osd_message(string.format("字幕延迟：%%+.1f 秒", d), 1.5)
end, { repeatable = true })

mp.add_key_binding("x", "anikino-sub-delay-plus", function()
  mp.command("add sub-delay 0.1")
  local d = mp.get_property_number("sub-delay", 0)
  mp.osd_message(string.format("字幕延迟：%%+.1f 秒", d), 1.5)
end, { repeatable = true })

-- 自动跳过 OP / ED（基于 MKV 章节名称匹配）
local function is_skippable_chapter(title)
  if not title then return false end
  local low = string.lower(title)
  local patterns = { "^op%%d*$", "opening", "intro", "片头", "^ed%%d*$", "ending", "outro", "片尾" }
  for _, pat in ipairs(patterns) do
    if string.find(low, pat) then
      return true
    end
  end
  return false
end

local last_skipped = -1
mp.observe_property("chapter", "number", function(_, idx)
  if not skip_intro_enabled or not idx or idx < 0 or idx == last_skipped then
    return
  end
  local list = mp.get_property_native("chapter-list")
  if not list then return end
  local cur = list[idx + 1]
  local next_ch = list[idx + 2]
  if cur and next_ch and is_skippable_chapter(cur.title) then
    last_skipped = idx
    mp.set_property_number("time-pos", next_ch.time)
    mp.osd_message("已自动跳过：" .. (cur.title or "片头/片尾"), 2.0)
  end
end)
`, skipFlag, escapedShaders)

	scriptPath := filepath.Join(scriptDir, "anikino-osd.lua")
	if err := os.WriteFile(scriptPath, []byte(luaSrc), 0o600); err != nil {
		return "", err
	}
	return scriptPath, nil
}
