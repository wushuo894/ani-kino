//go:build darwin

package player

import (
	"log"
	"math"
	"runtime"
	"strconv"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	glRGBA16F          = 0x881a
	glFloat            = 0x1406
	glFramebuffer      = 0x8d40
	glFramebufferReady = 0x8cd5
	glColorAttachment0 = 0x8ce0
	glTexture2D        = 0x0de1
	glTexture0         = 0x84c0
	glDrawTriangles    = 0x0004
	glVertexShader     = 0x8b31
	glFragmentShader   = 0x8b30
	glCompileStatus    = 0x8b81
	glLinkStatus       = 0x8b82
	edrReferenceNits   = 203 // mpv 将 HDR 的 SDR 参考白定义为 203 nits。
)

type edrTarget struct {
	primaries string
	peakNits  int
}

// edrFramebuffer 把 mpv 的归一化线性画面还原到 AppKit 的 EDR 参考白标尺。
type edrFramebuffer struct {
	texture, framebuffer, vertexArray, program uint32
	headroom                                   int32
	width, height                              int32
}

var (
	selViewWindow       objc.SEL
	selWindowScreen     objc.SEL
	selCanDisplayGamut  objc.SEL
	selSetOpenGLEDR     objc.SEL
	selPotentialEDR     objc.SEL
	selCurrentEDR       objc.SEL
	selRespondsTo       objc.SEL
	glGenTextures       func(int32, *uint32)
	glDeleteTextures    func(int32, *uint32)
	glBindTexture       func(uint32, uint32)
	glActiveTexture     func(uint32)
	glTexImage2D        func(uint32, int32, int32, int32, int32, int32, uint32, uint32, uintptr)
	glTexParameteri     func(uint32, uint32, int32)
	glGenFramebuffers   func(int32, *uint32)
	glDeleteFBOs        func(int32, *uint32)
	glBindFramebuffer   func(uint32, uint32)
	glCheckFramebuffer  func(uint32) uint32
	glFramebufferTex2D  func(uint32, uint32, uint32, uint32, int32)
	glGenVertexArrays   func(int32, *uint32)
	glDeleteVAOs        func(int32, *uint32)
	glBindVertexArray   func(uint32)
	glCreateShader      func(uint32) uint32
	glShaderSource      func(uint32, int32, **byte, *int32)
	glCompileShader     func(uint32)
	glGetShaderiv       func(uint32, uint32, *int32)
	glDeleteShader      func(uint32)
	glCreateProgram     func() uint32
	glAttachShader      func(uint32, uint32)
	glLinkProgram       func(uint32)
	glGetProgramiv      func(uint32, uint32, *int32)
	glDeleteProgram     func(uint32)
	glUseProgram        func(uint32)
	glGetUniformLoc     func(uint32, string) int32
	glUniform1f         func(int32, float32)
	glViewport          func(int32, int32, int32, int32)
	glGetFramebufferAtt func(uint32, uint32, uint32, *int32)
	glDrawArrays        func(uint32, int32, int32)
	glDisable           func(uint32)
	glGetEDRError       func() uint32
)

// initDarwinEDR 加载 AppKit 的显示器能力接口和 OpenGL 3.2 的离屏渲染入口。
func initDarwinEDR(glLib uintptr) {
	selViewWindow = objc.RegisterName("window")
	selWindowScreen = objc.RegisterName("screen")
	selCanDisplayGamut = objc.RegisterName("canRepresentDisplayGamut:")
	selSetOpenGLEDR = objc.RegisterName("setWantsExtendedDynamicRangeOpenGLSurface:")
	selPotentialEDR = objc.RegisterName("maximumPotentialExtendedDynamicRangeColorComponentValue")
	selCurrentEDR = objc.RegisterName("maximumExtendedDynamicRangeColorComponentValue")
	selRespondsTo = objc.RegisterName("respondsToSelector:")

	for _, entry := range []struct {
		fn   any
		name string
	}{
		{&glGenTextures, "glGenTextures"}, {&glDeleteTextures, "glDeleteTextures"},
		{&glBindTexture, "glBindTexture"}, {&glActiveTexture, "glActiveTexture"},
		{&glTexImage2D, "glTexImage2D"}, {&glTexParameteri, "glTexParameteri"},
		{&glGenFramebuffers, "glGenFramebuffers"}, {&glDeleteFBOs, "glDeleteFramebuffers"},
		{&glBindFramebuffer, "glBindFramebuffer"}, {&glCheckFramebuffer, "glCheckFramebufferStatus"},
		{&glFramebufferTex2D, "glFramebufferTexture2D"}, {&glGenVertexArrays, "glGenVertexArrays"},
		{&glDeleteVAOs, "glDeleteVertexArrays"}, {&glBindVertexArray, "glBindVertexArray"},
		{&glCreateShader, "glCreateShader"}, {&glShaderSource, "glShaderSource"},
		{&glCompileShader, "glCompileShader"}, {&glGetShaderiv, "glGetShaderiv"}, {&glDeleteShader, "glDeleteShader"},
		{&glCreateProgram, "glCreateProgram"}, {&glAttachShader, "glAttachShader"},
		{&glLinkProgram, "glLinkProgram"}, {&glGetProgramiv, "glGetProgramiv"},
		{&glDeleteProgram, "glDeleteProgram"}, {&glUseProgram, "glUseProgram"},
		{&glGetUniformLoc, "glGetUniformLocation"}, {&glUniform1f, "glUniform1f"},
		{&glViewport, "glViewport"}, {&glGetFramebufferAtt, "glGetFramebufferAttachmentParameteriv"},
		{&glDrawArrays, "glDrawArrays"}, {&glDisable, "glDisable"},
		{&glGetEDRError, "glGetError"},
	} {
		purego.RegisterLibFunc(entry.fn, glLib, entry.name)
	}
}

// screenEDR 读取当前窗口所在屏幕；系统亮度和跨屏移动都可能改变可用余量。
func (s *embeddedSurface) screenEDR(sourceHDR bool) edrTarget {
	var target edrTarget
	if !s.canEDR {
		return target
	}
	runOnMainSync(func() {
		window := objc.Send[objc.ID](s.glView, selViewWindow)
		screen := objc.Send[objc.ID](window, selWindowScreen)
		compatible := sourceHDR && !s.edrFailed.Load() && screen != 0 &&
			objc.Send[bool](screen, selRespondsTo, selPotentialEDR) &&
			objc.Send[float64](screen, selPotentialEDR) > 1
		if compatible != s.edrRequested {
			objc.Send[uintptr](s.glView, selSetOpenGLEDR, compatible)
			s.edrRequested = compatible
		}
		if !compatible {
			return
		}
		target.peakNits = edrPeakNits(objc.Send[float64](screen, selCurrentEDR))
		target.primaries = "bt.709"
		// NSOpenGLView 的浮点表面由 WindowServer 按显示色域合成。
		if objc.Send[bool](screen, selCanDisplayGamut, 2 /* NSDisplayGamutP3 */) {
			target.primaries = "display-p3"
		}
	})
	return target
}

// edrPeakNits 将相对 SDR 白的亮度换算为 mpv 的输出峰值。
func edrPeakNits(headroom float64) int {
	if headroom <= 1 || math.IsNaN(headroom) || math.IsInf(headroom, 0) {
		return edrReferenceNits
	}
	return clampInt(int(math.Floor(headroom*edrReferenceNits/5))*5, edrReferenceNits, 10000)
}

// updateEDROutput 只在确实有余量而且 mpv 接受线性输出时启用 HDR 渲染。
func updateEDROutput(s *embeddedSurface, sourceHDR, iccAuto bool, set func(string, string) bool) {
	if s == nil || !s.canEDR || (!sourceHDR && s.edrConfig.Load() == nil && !s.edrRequested) {
		return
	}
	next := s.screenEDR(sourceHDR)
	old := s.edrConfig.Load()
	if next.peakNits <= edrReferenceNits {
		if old != nil {
			s.edrConfig.Store(nil)
			s.displayedRange.Store(mpvDisplayUnknown)
			restoreSDROutput(iccAuto, set)
			s.signalRender()
		}
		return
	}
	if old != nil && next == *old {
		return
	}
	if old == nil || old.primaries != next.primaries {
		if !set("icc-profile-auto", "no") || !set("target-trc", "linear") || !set("target-prim", next.primaries) {
			s.rejectEDROutput(iccAuto, set)
			return
		}
	}
	if !set("target-peak", strconv.Itoa(next.peakNits)) {
		s.rejectEDROutput(iccAuto, set)
		return
	}
	s.edrConfig.Store(&next)
	s.signalRender()
	if old == nil {
		log.Printf("[AniKino][Player] 已启用 macOS HDR (EDR)：色域=%s 峰值=%d nits", next.primaries, next.peakNits)
	}
}

func restoreSDROutput(iccAuto bool, set func(string, string) bool) {
	set("target-trc", "auto")
	set("target-prim", "auto")
	set("target-peak", "auto")
	if iccAuto {
		set("icc-profile-auto", "yes")
	}
}

func (s *embeddedSurface) rejectEDROutput(iccAuto bool, set func(string, string) bool) {
	log.Print("[AniKino][Player] libmpv 未接受线性 HDR 输出，恢复 SDR 色调映射")
	s.edrFailed.Store(true)
	s.edrConfig.Store(nil)
	s.displayedRange.Store(mpvDisplayUnknown)
	restoreSDROutput(iccAuto, set)
	s.screenEDR(false)
	s.signalRender()
}

func hdrOutputConfigured(s *embeddedSurface) bool {
	return s != nil && s.edrConfig.Load() != nil
}

const (
	mpvDisplayUnknown uint32 = iota
	mpvDisplaySDR
	mpvDisplayEDR
)

// mpvDisplayOutput 返回最近一次成功呈现的 macOS 帧使用的动态范围。
func mpvDisplayOutput(s *embeddedSurface, _ *libmpvAPI, _ uintptr) (string, string) {
	if s != nil {
		switch s.displayedRange.Load() {
		case mpvDisplaySDR:
			return "sdr", ""
		case mpvDisplayEDR:
			return "hdr-edr", ""
		}
	}
	return "", ""
}

// newEDRFramebuffer 建立线性浮点中间画面和无顶点缓冲的全屏呈现程序。
func newEDRFramebuffer() *edrFramebuffer {
	vertex := compileEDRShader(glVertexShader, `#version 150
void main() {
    vec2 p = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
    gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0);
}`)
	fragment := compileEDRShader(glFragmentShader, `#version 150
uniform sampler2D frame;
uniform float headroom;
out vec4 color;
void main() {
    vec3 pixel = texelFetch(frame, ivec2(gl_FragCoord.xy), 0).rgb;
    color = vec4(pixel * headroom, 1.0);
}`)
	defer glDeleteShader(vertex)
	defer glDeleteShader(fragment)
	if vertex == 0 || fragment == 0 {
		return nil
	}
	program := glCreateProgram()
	if program == 0 {
		return nil
	}
	glAttachShader(program, vertex)
	glAttachShader(program, fragment)
	glLinkProgram(program)
	var linked int32
	glGetProgramiv(program, glLinkStatus, &linked)
	if linked == 0 {
		glDeleteProgram(program)
		return nil
	}
	f := &edrFramebuffer{program: program, headroom: glGetUniformLoc(program, "headroom")}
	glGenTextures(1, &f.texture)
	glGenFramebuffers(1, &f.framebuffer)
	glGenVertexArrays(1, &f.vertexArray)
	if f.texture == 0 || f.framebuffer == 0 || f.vertexArray == 0 || f.headroom < 0 {
		f.free()
		return nil
	}
	return f
}

func compileEDRShader(kind uint32, source string) uint32 {
	shader := glCreateShader(kind)
	if shader == 0 {
		return 0
	}
	code := append([]byte(source), 0)
	ptr := &code[0]
	glShaderSource(shader, 1, &ptr, nil)
	runtime.KeepAlive(code)
	glCompileShader(shader)
	var compiled int32
	glGetShaderiv(shader, glCompileStatus, &compiled)
	if compiled == 0 {
		glDeleteShader(shader)
		return 0
	}
	return shader
}

func (f *edrFramebuffer) resize(w, h int32) bool {
	if w == f.width && h == f.height {
		return true
	}
	glBindTexture(glTexture2D, f.texture)
	glTexParameteri(glTexture2D, 0x2801 /* GL_TEXTURE_MIN_FILTER */, 0x2600 /* GL_NEAREST */)
	glTexParameteri(glTexture2D, 0x2800 /* GL_TEXTURE_MAG_FILTER */, 0x2600)
	glTexImage2D(glTexture2D, 0, glRGBA16F, w, h, 0, glRGBA, glFloat, 0)
	glBindFramebuffer(glFramebuffer, f.framebuffer)
	glFramebufferTex2D(glFramebuffer, glColorAttachment0, glTexture2D, f.texture, 0)
	ready := glCheckFramebuffer(glFramebuffer) == glFramebufferReady
	glBindFramebuffer(glFramebuffer, 0)
	if ready {
		f.width, f.height = w, h
	}
	return ready
}

func (f *edrFramebuffer) present(target edrTarget) {
	glBindFramebuffer(glFramebuffer, 0)
	glViewport(0, 0, f.width, f.height)
	glDisable(0x0be2 /* GL_BLEND */)
	glDisable(0x0c11 /* GL_SCISSOR_TEST */)
	glUseProgram(f.program)
	glActiveTexture(glTexture0)
	glBindTexture(glTexture2D, f.texture)
	glUniform1f(f.headroom, float32(target.peakNits)/edrReferenceNits)
	glBindVertexArray(f.vertexArray)
	glDrawArrays(glDrawTriangles, 0, 3)
	glBindVertexArray(0)
	glUseProgram(0)
}

func (f *edrFramebuffer) free() {
	if f == nil {
		return
	}
	glDeleteTextures(1, &f.texture)
	glDeleteFBOs(1, &f.framebuffer)
	glDeleteVAOs(1, &f.vertexArray)
	glDeleteProgram(f.program)
}

// 现有截图格式为 SDR。将线性 EDR 样本转换为 sRGB，并把超出 SDR 白的高光限制在截图范围内。
func edrScreenshotSRGB(linear []float32, p3 bool) []byte {
	out := make([]byte, len(linear))
	for i := 0; i < len(linear); i += 4 {
		r, g, b := float64(linear[i]), float64(linear[i+1]), float64(linear[i+2])
		if p3 {
			r, g, b = 1.22494*r-0.22494*g, -0.04206*r+1.04206*g, -0.01964*r-0.07864*g+1.09828*b
		}
		out[i], out[i+1], out[i+2], out[i+3] = edrSRGBByte(r), edrSRGBByte(g), edrSRGBByte(b), 255
	}
	return out
}

func edrSRGBByte(value float64) byte {
	value = math.Min(1, math.Max(0, value))
	if value <= 0.0031308 {
		return byte(math.Round(value * 12.92 * 255))
	}
	return byte(math.Round((1.055*math.Pow(value, 1.0/2.4) - 0.055) * 255))
}
