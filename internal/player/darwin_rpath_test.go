package player

import (
	"debug/macho"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func buildTestMachO64(rpaths []string) []byte {
	buf := make([]byte, 4096)
	binary.LittleEndian.PutUint32(buf[0:4], machoMagic64)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(macho.CpuArm64))
	binary.LittleEndian.PutUint32(buf[12:16], uint32(macho.TypeDylib))

	pos := 32
	for _, rp := range rpaths {
		rawLen := 12 + len(rp) + 1
		cmdSize := (rawLen + 7) &^ 7
		binary.LittleEndian.PutUint32(buf[pos:pos+4], lcRpath)
		binary.LittleEndian.PutUint32(buf[pos+4:pos+8], uint32(cmdSize))
		binary.LittleEndian.PutUint32(buf[pos+8:pos+12], 12)
		copy(buf[pos+12:], rp)
		pos += cmdSize
	}

	binary.LittleEndian.PutUint32(buf[16:20], uint32(len(rpaths)))
	binary.LittleEndian.PutUint32(buf[20:24], uint32(pos-32))
	return buf
}

func TestEnsureDarwinDylibLoaderRpath_ReplacesNixPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "libmpv.dylib")
	raw := buildTestMachO64([]string{
		"/nix/store/c3rsxim0yvx0l895vfv31cr7y3a9vbv8-mk-pkg-libass-macos-arm64-0.17.1/lib",
		"/nix/store/4rb7ivhmrc21wv51hh1r378d3xnln7dr-mk-pkg-ffmpeg-macos-arm64-video-default-6.0/lib",
	})
	if err := os.WriteFile(p, raw, 0o755); err != nil {
		t.Fatal(err)
	}

	changed, err := ensureDarwinDylibLoaderRpath(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true")
	}

	// 验证标准库 debug/macho 可正常解析且包含 @loader_path
	mf, err := macho.Open(p)
	if err != nil {
		t.Fatalf("macho.Open failed: %v", err)
	}
	defer mf.Close()

	found := false
	for _, load := range mf.Loads {
		if rp, ok := load.(*macho.Rpath); ok && rp.Path == "@loader_path" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected @loader_path in LC_RPATH")
	}

	// 再次执行应幂等返回 changed=false
	changed2, err := ensureDarwinDylibLoaderRpath(p)
	if err != nil || changed2 {
		t.Fatalf("expected idempotent changed=false, got changed=%v err=%v", changed2, err)
	}
}

func TestEnsureDarwinDylibLoaderRpath_AppendsWhenNoRpath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "libass.dylib")
	raw := buildTestMachO64(nil)
	if err := os.WriteFile(p, raw, 0o755); err != nil {
		t.Fatal(err)
	}

	changed, err := ensureDarwinDylibLoaderRpath(p)
	if err != nil || !changed {
		t.Fatalf("expected changed=true, got changed=%v err=%v", changed, err)
	}

	mf, err := macho.Open(p)
	if err != nil {
		t.Fatalf("macho.Open failed: %v", err)
	}
	defer mf.Close()

	found := false
	for _, load := range mf.Loads {
		if rp, ok := load.(*macho.Rpath); ok && rp.Path == "@loader_path" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected appended @loader_path in LC_RPATH")
	}
}
