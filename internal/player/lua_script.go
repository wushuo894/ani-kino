package player

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// EnsureLuaScript 在运行时目录生成内置的 AniKino 现代影院 OSC 控制界面与扩展脚本：
// - 顶部沉浸标题栏（作品名 + 当前画质徽章 + 时钟）
// - 底部现代影院控制栏（可拖拽进度条 + 悬停时间预览 + 章节刻度 + 播放/暂停 + 音量 + 画质/倍速/音轨/字幕/全屏）
// - F1~F4 实时热切 4 档画质预设、z/x 字幕时间轴微调、自动识别并跳过 OP/ED
func EnsureLuaScript(runtimeDir, shaderDir, mediaTitle, initPresetID string, skipIntro bool) (string, error) {
	scriptDir := filepath.Join(runtimeDir, "scripts")
	if err := os.MkdirAll(scriptDir, 0o700); err != nil {
		return "", err
	}

	anime4kPaths := ResolveShaderPaths(shaderDir, ResolvePreset("anime4k"))
	sep := ":"
	if runtime.GOOS == "windows" {
		sep = ";"
	}
	escapedShaders := luaEscape(strings.Join(anime4kPaths, sep))
	escapedTitle := luaEscape(mediaTitle)
	if initPresetID == "" {
		initPresetID = "anime4k"
	}
	escapedPreset := luaEscape(initPresetID)
	skipFlag := "false"
	if skipIntro {
		skipFlag = "true"
	}

	luaSrc := fmt.Sprintf(`-- AniKino 现代影院自制 OSC 与画质控制脚本（由 AniKino 自动生成）
local mp = require 'mp'
local assdraw = require 'mp.assdraw'

local skip_intro_enabled = %s
local anime4k_shaders = "%s"
local initial_title = "%s"
local current_preset = "%s"

local preset_order = { "original", "enhance", "anime4k", "hdr" }
local preset_labels = {
  original = "原画直出",
  enhance  = "轻度增强",
  anime4k  = "Anime4K",
  hdr      = "HDR 优化",
}

local speed_order = { 1.0, 1.25, 1.5, 2.0, 0.75 }

-- UI 状态
local ui_visible = true
local ui_opacity = 1.0
local mouse_x, mouse_y = 0, 0
local dragging_seek = false
local hide_timer = nil
local toast_text = ""
local toast_timer = nil
local last_click_time = 0
local hover_btn = nil
local buttons = {}
local skip_btn_rect = nil
local current_skip_info = nil -- { kind = "op"|"ed", label = "跳过片头", target = sec }

local ov = mp.create_osd_overlay("ass-events")

local function ass_escape(s)
  if not s then return "" end
  s = tostring(s)
  s = s:gsub("\\", "\\\\")
  s = s:gsub("{", "\\{")
  s = s:gsub("}", "\\}")
  return s
end

local function format_time(sec)
  if not sec or sec < 0 then sec = 0 end
  sec = math.floor(sec)
  local h = math.floor(sec / 3600)
  local m = math.floor((sec %% 3600) / 60)
  local s = sec %% 60
  if h > 0 then
    return string.format("%%d:%%02d:%%02d", h, m, s)
  end
  return string.format("%%02d:%%02d", m, s)
end

local render -- 前向声明

local function show_toast(msg, dur)
  toast_text = msg or ""
  if toast_timer then toast_timer:kill() end
  toast_timer = mp.add_timeout(dur or 2.0, function()
    toast_text = ""
    render()
  end)
  render()
end

local function apply_preset(id)
  current_preset = id
  if id == "original" then
    mp.set_property("glsl-shaders", "")
    mp.set_property("deband", "no")
    show_toast("画质预设：原画直出", 2.0)
  elseif id == "enhance" then
    mp.set_property("glsl-shaders", "")
    mp.set_property("deband", "yes")
    show_toast("画质预设：轻度增强（去色带）", 2.0)
  elseif id == "anime4k" then
    mp.set_property("deband", "yes")
    mp.set_property("glsl-shaders", anime4k_shaders)
    if anime4k_shaders == "" then
      show_toast("Anime4K：请先在设置页下载着色器", 2.6)
    else
      show_toast("画质预设：动漫超分（Anime4K）", 2.0)
    end
  elseif id == "hdr" then
    mp.set_property("glsl-shaders", "")
    mp.set_property("deband", "yes")
    mp.set_property("tone-mapping", "spline")
    mp.set_property("tone-mapping-mode", "hybrid")
    show_toast("画质预设：影视 HDR 优化", 2.0)
  end
  render()
end

local function cycle_preset()
  for i, id in ipairs(preset_order) do
    if id == current_preset then
      local next_id = preset_order[(i %% #preset_order) + 1]
      apply_preset(next_id)
      return
    end
  end
  apply_preset("anime4k")
end

local function cycle_speed()
  local cur = mp.get_property_number("speed", 1.0)
  local next_sp = speed_order[1]
  for i, sp in ipairs(speed_order) do
    if math.abs(cur - sp) < 0.05 then
      next_sp = speed_order[(i %% #speed_order) + 1]
      break
    end
  end
  mp.set_property_number("speed", next_sp)
  show_toast(string.format("播放倍速：%%.2gx", next_sp), 1.6)
end

local function cycle_audio()
  mp.command("cycle audio")
  mp.add_timeout(0.08, function()
    local tracks = mp.get_property_native("track-list") or {}
    for _, t in ipairs(tracks) do
      if t.type == "audio" and t.selected then
        local name = t.title or t.lang or ("轨道 " .. tostring(t.id))
        show_toast("音轨：" .. name, 1.8)
        return
      end
    end
    show_toast("音轨：已关闭", 1.6)
  end)
end

local function cycle_sub()
  mp.command("cycle sub")
  mp.add_timeout(0.08, function()
    local tracks = mp.get_property_native("track-list") or {}
    for _, t in ipairs(tracks) do
      if t.type == "sub" and t.selected then
        local name = t.title or t.lang or ("字幕 " .. tostring(t.id))
        show_toast("字幕：" .. name, 1.8)
        return
      end
    end
    show_toast("字幕：已关闭", 1.6)
  end)
end

-- 绘制圆角矩形辅助
local function draw_round_rect(x, y, w, h, r, color_bgr, alpha_hex, border_bgr, border_alpha)
  local a = assdraw.ass_new()
  a:draw_start()
  a:round_rect_cw(0, 0, w, h, r)
  a:draw_stop()
  local bord = 0
  local bstyle = ""
  if border_bgr then
    bord = 1
    bstyle = string.format("\\3c&H%%s&\\3a&H%%s&", border_bgr, border_alpha or "D8")
  end
  return string.format(
    "{\\an7\\pos(%%.1f,%%.1f)\\bord%%d\\shad0\\1c&H%%s&\\1a&H%%s&%%s\\p1}%%s{\\p0}",
    x, y, bord, color_bgr, alpha_hex, bstyle, a.text
  )
end

local function add_button(id, x, y, w, h, on_click)
  table.insert(buttons, { id = id, x = x, y = y, w = w, h = h, on_click = on_click })
end

local function in_rect(px, py, r)
  return px >= r.x and px <= r.x + r.w and py >= r.y and py <= r.y + r.h
end

local function in_control_zone(x, y, w, h)
  return y >= h - 108 or y <= 60
end

local function schedule_hide()
  if hide_timer then hide_timer:kill() end
  hide_timer = mp.add_timeout(2.2, function()
    local w, h = mp.get_osd_size()
    local paused = mp.get_property_bool("pause", false)
    if dragging_seek or paused or (w and h and in_control_zone(mouse_x, mouse_y, w, h)) then
      schedule_hide()
      return
    end
    ui_visible = false
    render()
  end)
end

local function wake_ui()
  ui_visible = true
  schedule_hide()
  render()
end

-- 核心渲染函数
render = function()
  local w, h = mp.get_osd_size()
  if not w or w <= 0 or not h or h <= 0 then return end

  local lines = {}
  buttons = {}
  hover_btn = nil

  local pos = mp.get_property_number("time-pos", 0) or 0
  local dur = mp.get_property_number("duration", 0) or 0
  local paused = mp.get_property_bool("pause", false)
  local muted = mp.get_property_bool("mute", false)
  local vol = math.floor((mp.get_property_number("volume", 100) or 100) + 0.5)
  local speed = mp.get_property_number("speed", 1.0) or 1.0
  local fs = mp.get_property_bool("fullscreen", false)
  local cache_end = mp.get_property_number("demuxer-cache-time", 0) or 0
  local chapters = mp.get_property_native("chapter-list") or {}
  local title = initial_title ~= "" and initial_title or (mp.get_property("media-title") or "AniKino")

  -- 1. 顶部与底部控制界面（仅在 ui_visible 时绘制）
  if ui_visible then
    -- 顶部柔和暗幕条（分层模拟渐变）
    table.insert(lines, draw_round_rect(0, 0, w, 58, 0, "140E0B", "52"))
    table.insert(lines, draw_round_rect(0, 58, w, 24, 0, "140E0B", "A8"))

    -- 顶部标题（左侧避开 macOS 红绿灯留出边距）
    local title_x = 84
    table.insert(lines, string.format(
      "{\\an4\\pos(%%d,30)\\fnPingFang SC\\fs17\\b1\\bord0\\shad1\\4a&H80&\\1c&HFFFFFF&}%%s",
      title_x, ass_escape(title)
    ))

    -- 顶部右上：当前画质徽章 + 时钟
    local clock_str = os.date("%%H:%%M")
    table.insert(lines, string.format(
      "{\\an6\\pos(%%d,30)\\fnPingFang SC\\fs14\\b0\\bord0\\shad0\\1c&HCCCCCC&}%%s",
      w - 24, clock_str
    ))
    local badge_text = preset_labels[current_preset] or current_preset
    local badge_w = 88
    local badge_x = w - 76 - badge_w
    table.insert(lines, draw_round_rect(badge_x, 17, badge_w, 26, 13, "F88C81", "C6", "F88C81", "88"))
    table.insert(lines, string.format(
      "{\\an5\\pos(%%.1f,30)\\fnPingFang SC\\fs12\\b1\\bord0\\shad0\\1c&HFFFFFF&}%%s",
      badge_x + badge_w / 2, ass_escape(badge_text)
    ))

    -- 底部柔和暗幕
    local bar_h = 98
    local bar_top = h - bar_h
    table.insert(lines, draw_round_rect(0, bar_top - 26, w, 26, 0, "140E0B", "B8"))
    table.insert(lines, draw_round_rect(0, bar_top, w, bar_h, 0, "140E0B", "3A"))

    -- 进度条区域
    local pad_x = 28
    local seek_x = pad_x
    local seek_w = math.max(120, w - pad_x * 2)
    local seek_y = h - 62
    local seek_hit = { x = seek_x, y = seek_y - 12, w = seek_w, h = 24 }
    local seek_hover = dragging_seek or in_rect(mouse_x, mouse_y, seek_hit)
    local track_h = seek_hover and 6 or 4
    local track_y = seek_y - track_h / 2

    -- 轨道底色
    table.insert(lines, draw_round_rect(seek_x, track_y, seek_w, track_h, track_h / 2, "FFFFFF", "C8"))

    -- 缓冲条
    if dur > 0 and cache_end > 0 then
      local cw = math.min(1, cache_end / dur) * seek_w
      if cw > 2 then
        table.insert(lines, draw_round_rect(seek_x, track_y, cw, track_h, track_h / 2, "FFFFFF", "9E"))
      end
    end

    -- 已播进度（靛蓝 #818cf8 -> BGR F88C81）
    local pct = (dur > 0) and math.max(0, math.min(1, pos / dur)) or 0
    local fill_w = pct * seek_w
    if fill_w > 1 then
      table.insert(lines, draw_round_rect(seek_x, track_y, fill_w, track_h, track_h / 2, "F88C81", "00"))
    end

    -- 章节刻度点
    if dur > 0 and #chapters > 1 then
      for i = 2, #chapters do
        local ch = chapters[i]
        if ch.time and ch.time > 0 and ch.time < dur then
          local cx = seek_x + (ch.time / dur) * seek_w
          table.insert(lines, draw_round_rect(cx - 1.5, track_y - 1, 3, track_h + 2, 1.5, "FFFFFF", "44"))
        end
      end
    end

    -- 悬停/拖拽圆点与时间预览气泡
    if seek_hover and dur > 0 then
      local knob_r = 7
      local knob_x = seek_x + fill_w
      table.insert(lines, draw_round_rect(knob_x - knob_r, seek_y - knob_r, knob_r * 2, knob_r * 2, knob_r, "FFFFFF", "00"))

      local hpct = math.max(0, math.min(1, (mouse_x - seek_x) / seek_w))
      local hsec = hpct * dur
      local tip = format_time(hsec)
      for i = #chapters, 1, -1 do
        if chapters[i].time and hsec >= chapters[i].time and chapters[i].title and chapters[i].title ~= "" then
          tip = tip .. " · " .. chapters[i].title
          break
        end
      end
      local tip_w = math.min(260, math.max(66, #tip * 8 + 20))
      local tip_x = math.max(pad_x, math.min(w - pad_x - tip_w, mouse_x - tip_w / 2))
      local tip_y = seek_y - 42
      table.insert(lines, draw_round_rect(tip_x, tip_y, tip_w, 26, 8, "1A1511", "26", "FFFFFF", "D0"))
      table.insert(lines, string.format(
        "{\\an5\\pos(%%.1f,%%.1f)\\fnPingFang SC\\fs12\\b1\\bord0\\shad0\\1c&HFFFFFF&}%%s",
        tip_x + tip_w / 2, tip_y + 13, ass_escape(tip)
      ))
    end

    -- 按钮行基线
    local row_y = h - 30

    -- 左下：播放/暂停按钮
    local play_btn = { x = pad_x, y = row_y - 16, w = 34, h = 32 }
    local play_hov = in_rect(mouse_x, mouse_y, play_btn)
    if play_hov then
      hover_btn = "play"
      table.insert(lines, draw_round_rect(play_btn.x, play_btn.y, play_btn.w, play_btn.h, 9, "FFFFFF", "D4"))
    end
    -- 矢量播放/暂停图标
    local icx = play_btn.x + play_btn.w / 2
    local icy = row_y
    if paused then
      local a = assdraw.ass_new()
      a:draw_start()
      a:move_to(-5, -7)
      a:line_to(7, 0)
      a:line_to(-5, 7)
      a:draw_stop()
      table.insert(lines, string.format("{\\an7\\pos(%%.1f,%%.1f)\\bord0\\shad0\\1c&HFFFFFF&\\p1}%%s{\\p0}", icx, icy, a.text))
    else
      table.insert(lines, draw_round_rect(icx - 6, icy - 7, 4, 14, 1.5, "FFFFFF", "00"))
      table.insert(lines, draw_round_rect(icx + 2, icy - 7, 4, 14, 1.5, "FFFFFF", "00"))
    end
    add_button("play", play_btn.x, play_btn.y, play_btn.w, play_btn.h, function()
      mp.command("cycle pause")
    end)

    -- 左下：音量胶囊
    local vol_label = muted and "静音" or ("音量 " .. tostring(vol) .. "%%")
    local vol_btn = { x = pad_x + 42, y = row_y - 15, w = 74, h = 30 }
    local vol_hov = in_rect(mouse_x, mouse_y, vol_btn)
    if vol_hov then
      hover_btn = "vol"
      table.insert(lines, draw_round_rect(vol_btn.x, vol_btn.y, vol_btn.w, vol_btn.h, 15, "FFFFFF", "D4"))
    end
    table.insert(lines, string.format(
      "{\\an5\\pos(%%.1f,%%.1f)\\fnPingFang SC\\fs12.5\\b0\\bord0\\shad0\\1c&H%%s&}%%s",
      vol_btn.x + vol_btn.w / 2, row_y, muted and "8888FF" or "E5E7EB", vol_label
    ))
    add_button("vol", vol_btn.x, vol_btn.y, vol_btn.w, vol_btn.h, function()
      mp.command("cycle mute")
      show_toast(mp.get_property_bool("mute", false) and "已静音" or ("音量：" .. tostring(vol) .. "%%"), 1.4)
    end)

    -- 左下：时间显示
    local time_str = format_time(pos) .. "  /  " .. format_time(dur)
    table.insert(lines, string.format(
      "{\\an4\\pos(%%d,%%.1f)\\fnMenlo\\fs13\\b0\\bord0\\shad0\\1c&HD1D5DB&}%%s",
      pad_x + 126, row_y, time_str
    ))

    -- 右下功能胶囊按钮组（从右向左排布）
    local right_defs = {
      { id = "fs", label = fs and "退出全屏" or "全屏", w = fs and 74 or 54, fn = function() mp.command("cycle fullscreen") end },
      { id = "sub", label = "字幕", w = 52, fn = cycle_sub },
      { id = "audio", label = "音轨", w = 52, fn = cycle_audio },
      { id = "speed", label = string.format("%%.2gx", speed), w = 54, fn = cycle_speed },
      { id = "preset", label = preset_labels[current_preset] or "画质", w = 78, accent = true, fn = cycle_preset },
    }
    local cursor_x = w - pad_x
    for _, b in ipairs(right_defs) do
      local bx = cursor_x - b.w
      local by = row_y - 15
      local rect = { x = bx, y = by, w = b.w, h = 30 }
      local hov = in_rect(mouse_x, mouse_y, rect)
      if hov then hover_btn = b.id end
      local bg_col = b.accent and "F88C81" or "FFFFFF"
      local bg_alpha = hov and (b.accent and "98" or "CC") or (b.accent and "C4" or "E4")
      table.insert(lines, draw_round_rect(bx, by, b.w, 30, 15, bg_col, bg_alpha, bg_col, b.accent and "A0" or "DC"))
      table.insert(lines, string.format(
        "{\\an5\\pos(%%.1f,%%.1f)\\fnPingFang SC\\fs12.5\\b%%d\\bord0\\shad0\\1c&HFFFFFF&}%%s",
        bx + b.w / 2, row_y, b.accent and 1 or 0, ass_escape(b.label)
      ))
      add_button(b.id, bx, by, b.w, 30, b.fn)
      cursor_x = bx - 8
    end
  end

  -- 2. 右下角「跳过片头 / 跳过片尾」悬浮胶囊按钮（独立于控制栏隐藏状态，进入 OP/ED 章节即出现）
  skip_btn_rect = nil
  if current_skip_info then
    local sk_label = current_skip_info.label .. "  →"
    local sk_w = 136
    local sk_h = 38
    local sk_x = w - 28 - sk_w
    local sk_y = ui_visible and (h - 118 - sk_h) or (h - 36 - sk_h)
    skip_btn_rect = { x = sk_x, y = sk_y, w = sk_w, h = sk_h }
    local sk_hov = in_rect(mouse_x, mouse_y, skip_btn_rect)
    local sk_bg = sk_hov and "FFFFFF" or "1A1511"
    local sk_alpha = sk_hov and "08" or "28"
    local sk_txt = sk_hov and "140E0B" or "FFFFFF"
    table.insert(lines, draw_round_rect(sk_x, sk_y, sk_w, sk_h, 19, sk_bg, sk_alpha, "FFFFFF", sk_hov and "00" or "90"))
    table.insert(lines, string.format(
      "{\\an5\\pos(%%.1f,%%.1f)\\fnPingFang SC\\fs13.5\\b1\\bord0\\shad0\\1c&H%%s&}%%s",
      sk_x + sk_w / 2, sk_y + sk_h / 2, sk_txt, ass_escape(sk_label)
    ))
  end

  -- 3. 顶部居中 Toast 提示胶囊（不受 UI 隐藏影响）
  if toast_text ~= "" then
    local tw = math.min(w - 80, math.max(120, #toast_text * 9 + 34))
    local tx = (w - tw) / 2
    local ty = 72
    table.insert(lines, draw_round_rect(tx, ty, tw, 34, 17, "1A1511", "26", "FFFFFF", "CC"))
    table.insert(lines, string.format(
      "{\\an5\\pos(%%.1f,%%.1f)\\fnPingFang SC\\fs13.5\\b1\\bord0\\shad0\\1c&HFFFFFF&}%%s",
      w / 2, ty + 17, ass_escape(toast_text)
    ))
  end

  ov.res_x = w
  ov.res_y = h
  ov.data = table.concat(lines, "\n")
  ov:update()
end

-- 进度条 Seek 计算
local function seek_to_mouse()
  local w, _ = mp.get_osd_size()
  local dur = mp.get_property_number("duration", 0) or 0
  if not w or w <= 0 or dur <= 0 then return end
  local seek_x = 28
  local seek_w = math.max(120, w - 56)
  local pct = math.max(0, math.min(1, (mouse_x - seek_x) / seek_w))
  mp.set_property_number("time-pos", pct * dur)
end

-- 鼠标与按键绑定
mp.observe_property("mouse-pos", "native", function(_, m)
  if not m then return end
  if m.x == mouse_x and m.y == mouse_y then return end
  mouse_x, mouse_y = m.x, m.y
  if dragging_seek then
    seek_to_mouse()
  end
  wake_ui()
end)

mp.add_forced_key_binding("MBTN_LEFT", "anikino-mbtn-left", function(ev)
  local w, h = mp.get_osd_size()
  if not w or not h then return end

  if ev.event == "up" then
    if dragging_seek then
      dragging_seek = false
      schedule_hide()
      render()
    end
    return
  end

  if ev.event ~= "down" then return end

  -- 0. 优先命中右下角「跳过片头 / 跳过片尾」悬浮按钮（即使控制栏隐藏也可直接点）
  if skip_btn_rect and current_skip_info and in_rect(mouse_x, mouse_y, skip_btn_rect) then
    local info = current_skip_info
    current_skip_info = nil
    skip_btn_rect = nil
    if info.target then
      mp.set_property_number("time-pos", info.target)
    else
      local d = mp.get_property_number("duration", 0) or 0
      if d > 2 then mp.set_property_number("time-pos", d - 0.5) end
    end
    show_toast("已" .. info.label, 1.8)
    render()
    return
  end

  wake_ui()

  -- 1. 优先命中底部功能按钮
  for _, b in ipairs(buttons) do
    if in_rect(mouse_x, mouse_y, b) then
      b.on_click()
      render()
      return
    end
  end

  -- 2. 命中进度条区域 -> 立即跳转并开始拖拽
  local seek_y = h - 62
  if mouse_x >= 28 and mouse_x <= w - 28 and mouse_y >= seek_y - 14 and mouse_y <= seek_y + 14 then
    dragging_seek = true
    seek_to_mouse()
    render()
    return
  end

  -- 3. 画面空白处：双击全屏，单击播放/暂停
  if not in_control_zone(mouse_x, mouse_y, w, h) then
    local now = mp.get_time()
    if now - last_click_time < 0.3 then
      last_click_time = 0
      mp.command("cycle fullscreen")
    else
      last_click_time = now
      mp.command("cycle pause")
    end
  end
end, { complex = true })

mp.add_key_binding("WHEEL_UP", "anikino-vol-up", function()
  mp.command("add volume 5")
  local v = math.floor((mp.get_property_number("volume", 100) or 100) + 0.5)
  show_toast("音量：" .. tostring(v) .. "%%", 1.2)
end)

mp.add_key_binding("WHEEL_DOWN", "anikino-vol-down", function()
  mp.command("add volume -5")
  local v = math.floor((mp.get_property_number("volume", 100) or 100) + 0.5)
  show_toast("音量：" .. tostring(v) .. "%%", 1.2)
end)

-- 画质预设快捷键（F1~F4）
mp.add_key_binding("F1", "anikino-preset-original", function() apply_preset("original") end)
mp.add_key_binding("F2", "anikino-preset-enhance", function() apply_preset("enhance") end)
mp.add_key_binding("F3", "anikino-preset-anime4k", function() apply_preset("anime4k") end)
mp.add_key_binding("F4", "anikino-preset-hdr", function() apply_preset("hdr") end)

-- 字幕时间轴微调（z / x ±0.1s）
mp.add_key_binding("z", "anikino-sub-delay-minus", function()
  mp.command("add sub-delay -0.1")
  local d = mp.get_property_number("sub-delay", 0)
  show_toast(string.format("字幕延迟：%%+.1f 秒", d), 1.5)
end, { repeatable = true })

mp.add_key_binding("x", "anikino-sub-delay-plus", function()
  mp.command("add sub-delay 0.1")
  local d = mp.get_property_number("sub-delay", 0)
  show_toast(string.format("字幕延迟：%%+.1f 秒", d), 1.5)
end, { repeatable = true })

-- 识别 MKV 片头 / 片尾章节，在右下角显示「跳过片头 / 跳过片尾」悬浮按钮（支持 Tab 快捷跳过）
local function detect_chapter_kind(title)
  if not title then return nil end
  local low = string.lower(title)
  local op_pats = { "^op%%d*$", "opening", "intro", "片头" }
  for _, pat in ipairs(op_pats) do
    if string.find(low, pat) then return "op" end
  end
  local ed_pats = { "^ed%%d*$", "ending", "outro", "片尾" }
  for _, pat in ipairs(ed_pats) do
    if string.find(low, pat) then return "ed" end
  end
  return nil
end

local function update_skip_state(idx)
  if not skip_intro_enabled or not idx or idx < 0 then
    current_skip_info = nil
    render()
    return
  end
  local list = mp.get_property_native("chapter-list")
  if not list then
    current_skip_info = nil
    render()
    return
  end
  local cur = list[idx + 1]
  local next_ch = list[idx + 2]
  local kind = cur and detect_chapter_kind(cur.title) or nil
  if kind == "op" and next_ch and next_ch.time then
    current_skip_info = { kind = "op", label = "跳过片头", target = next_ch.time }
  elseif kind == "ed" then
    local target = (next_ch and next_ch.time) or nil
    current_skip_info = { kind = "ed", label = "跳过片尾", target = target }
  else
    current_skip_info = nil
  end
  render()
end

mp.observe_property("chapter", "number", function(_, idx)
  update_skip_state(idx)
end)

mp.add_key_binding("TAB", "anikino-skip-op-ed", function()
  if not current_skip_info then return end
  local info = current_skip_info
  current_skip_info = nil
  if info.target then
    mp.set_property_number("time-pos", info.target)
  else
    local d = mp.get_property_number("duration", 0) or 0
    if d > 2 then mp.set_property_number("time-pos", d - 0.5) end
  end
  show_toast("已" .. info.label, 1.8)
  render()
end)

-- 监听播放状态定时刷新控制栏
mp.observe_property("pause", "bool", function() wake_ui() end)
mp.observe_property("fullscreen", "bool", function() render() end)
mp.observe_property("volume", "number", function() render() end)
mp.observe_property("mute", "bool", function() render() end)
mp.observe_property("speed", "number", function() render() end)
mp.observe_property("osd-dimensions", "native", function() render() end)

mp.add_periodic_timer(0.5, function()
  if ui_visible then
    render()
  end
end)

schedule_hide()
render()
`, skipFlag, escapedShaders, escapedTitle, escapedPreset)

	scriptPath := filepath.Join(scriptDir, "anikino-osd.lua")
	if err := os.WriteFile(scriptPath, []byte(luaSrc), 0o600); err != nil {
		return "", err
	}
	return scriptPath, nil
}

func luaEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}

