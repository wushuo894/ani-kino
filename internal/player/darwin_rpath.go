package player

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

const (
	machoMagic64    uint32 = 0xfeedfacf
	machoFatMagic   uint32 = 0xcafebabe
	machoFatMagic64 uint32 = 0xcafebabf
	lcRpath         uint32 = 0x8000001c
	lcSegment64     uint32 = 0x19
	loaderPathStr          = "@loader_path"
)

// ensureDarwinDylibLoaderRpath 纯 Go 修改 Mach-O 的 LC_RPATH，确保包含 "@loader_path"。
// 彻底摆脱对 Xcode Command Line Tools（install_name_tool）的依赖，让未安装 CLT 的纯净 macOS 也能正常加载 libmpv。
func ensureDarwinDylibLoaderRpath(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if len(data) < 32 {
		return false, nil
	}

	magicBE := binary.BigEndian.Uint32(data[:4])
	changed := false

	switch magicBE {
	case machoFatMagic:
		// Universal/Fat 32-bit header: magic(4) + nfat_arch(4) + n * 20 bytes
		narch := int(binary.BigEndian.Uint32(data[4:8]))
		if 8+narch*20 > len(data) {
			return false, fmt.Errorf("无效的 Fat Mach-O 头部")
		}
		for i := 0; i < narch; i++ {
			off := 8 + i*20
			sliceOff := int(binary.BigEndian.Uint32(data[off+8 : off+12]))
			sliceSize := int(binary.BigEndian.Uint32(data[off+12 : off+16]))
			if sliceOff < 0 || sliceSize < 32 || sliceOff+sliceSize > len(data) {
				continue
			}
			c, err := patchMachO64Slice(data[sliceOff : sliceOff+sliceSize])
			if err != nil {
				return false, err
			}
			if c {
				changed = true
			}
		}
	case machoFatMagic64:
		// Universal/Fat 64-bit header: magic(4) + nfat_arch(4) + n * 32 bytes
		narch := int(binary.BigEndian.Uint32(data[4:8]))
		if 8+narch*32 > len(data) {
			return false, fmt.Errorf("无效的 Fat64 Mach-O 头部")
		}
		for i := 0; i < narch; i++ {
			off := 8 + i*32
			sliceOff := int(binary.BigEndian.Uint64(data[off+8 : off+16]))
			sliceSize := int(binary.BigEndian.Uint64(data[off+16 : off+24]))
			if sliceOff < 0 || sliceSize < 32 || sliceOff+sliceSize > len(data) {
				continue
			}
			c, err := patchMachO64Slice(data[sliceOff : sliceOff+sliceSize])
			if err != nil {
				return false, err
			}
			if c {
				changed = true
			}
		}
	default:
		c, err := patchMachO64Slice(data)
		if err != nil {
			return false, err
		}
		changed = c
	}

	if !changed {
		return false, nil
	}
	info, statErr := os.Stat(path)
	perm := os.FileMode(0o755)
	if statErr == nil && info.Mode().Perm() != 0 {
		perm = info.Mode().Perm()
	}
	if err := os.WriteFile(path, data, perm); err != nil {
		return false, err
	}
	return true, nil
}

// patchMachO64Slice 就地修补单个 64-bit little-endian Mach-O 切片的 LC_RPATH。
func patchMachO64Slice(slice []byte) (bool, error) {
	if len(slice) < 32 {
		return false, nil
	}
	if binary.LittleEndian.Uint32(slice[:4]) != machoMagic64 {
		return false, nil
	}

	ncmds := int(binary.LittleEndian.Uint32(slice[16:20]))
	sizeofcmds := int(binary.LittleEndian.Uint32(slice[20:24]))
	cmdsStart := 32
	cmdsEnd := cmdsStart + sizeofcmds
	if cmdsEnd > len(slice) {
		return false, fmt.Errorf("Mach-O load commands 越界")
	}

	// 记录可就地覆写的旧 rpath（优先 /nix/store/ 或任意绝对路径）以及第一个 section 的文件偏移（用于兜底追加）。
	type rpathSlot struct {
		strStart int
		strEnd   int
		isNix    bool
	}
	var candidate *rpathSlot
	minSectionOff := len(slice)

	pos := cmdsStart
	for i := 0; i < ncmds && pos+8 <= cmdsEnd; i++ {
		cmd := binary.LittleEndian.Uint32(slice[pos : pos+4])
		cmdsize := int(binary.LittleEndian.Uint32(slice[pos+4 : pos+8]))
		if cmdsize < 8 || pos+cmdsize > cmdsEnd {
			return false, fmt.Errorf("Mach-O load command 长度异常")
		}

		if cmd == lcRpath && cmdsize >= 12 {
			pathOff := int(binary.LittleEndian.Uint32(slice[pos+8 : pos+12]))
			if pathOff >= 12 && pathOff < cmdsize {
				strStart := pos + pathOff
				strEnd := pos + cmdsize
				raw := slice[strStart:strEnd]
				if nul := bytes.IndexByte(raw, 0); nul >= 0 {
					raw = raw[:nul]
				}
				val := string(raw)
				if val == loaderPathStr {
					// 已经包含 @loader_path，无需修改
					return false, nil
				}
				if strEnd-strStart >= len(loaderPathStr)+1 {
					isNix := bytes.HasPrefix(raw, []byte("/nix/store/"))
					if candidate == nil || (isNix && !candidate.isNix) {
						candidate = &rpathSlot{strStart: strStart, strEnd: strEnd, isNix: isNix}
					}
				}
			}
		} else if cmd == lcSegment64 && cmdsize >= 72 {
			nsects := int(binary.LittleEndian.Uint32(slice[pos+64 : pos+68]))
			sectPos := pos + 72
			for s := 0; s < nsects && sectPos+80 <= pos+cmdsize; s++ {
				// section_64.offset 位于结构体第 48..52 字节
				off := int(binary.LittleEndian.Uint32(slice[sectPos+48 : sectPos+52]))
				if off > 0 && off < minSectionOff {
					minSectionOff = off
				}
				sectPos += 80
			}
		}

		pos += cmdsize
	}

	// 1. 优先就地覆写一条旧构建路径（如 /nix/store/...），不改变任何偏移与文件大小。
	if candidate != nil {
		copy(slice[candidate.strStart:], loaderPathStr)
		for i := candidate.strStart + len(loaderPathStr); i < candidate.strEnd; i++ {
			slice[i] = 0
		}
		return true, nil
	}

	// 2. 若原 dylib 无可覆写的 LC_RPATH，则在 load commands 末尾的零填充空间追加一条 32 字节 LC_RPATH。
	const newCmdSize = 32 // 12 (header) + 13 ("@loader_path\0") + 7 padding (8 字节对齐)
	if cmdsEnd+newCmdSize <= minSectionOff && cmdsEnd+newCmdSize <= len(slice) {
		allZero := true
		for _, b := range slice[cmdsEnd : cmdsEnd+newCmdSize] {
			if b != 0 {
				allZero = false
				break
			}
		}
		if allZero {
			binary.LittleEndian.PutUint32(slice[cmdsEnd:cmdsEnd+4], lcRpath)
			binary.LittleEndian.PutUint32(slice[cmdsEnd+4:cmdsEnd+8], newCmdSize)
			binary.LittleEndian.PutUint32(slice[cmdsEnd+8:cmdsEnd+12], 12)
			copy(slice[cmdsEnd+12:], loaderPathStr)
			binary.LittleEndian.PutUint32(slice[16:20], uint32(ncmds+1))
			binary.LittleEndian.PutUint32(slice[20:24], uint32(sizeofcmds+newCmdSize))
			return true, nil
		}
	}

	return false, nil
}
