package player

// avPlayerVideoOutput 描述 FFmpeg 的视频样本标记、位流过滤和杜比视界信令。
type avPlayerVideoOutput struct {
	tag, filter string
	dolbyVision bool
}

// avPlayerVideoPolicy 统一选择输出信令。MP4 与 MPEG-TS/Matroska 的 P7 输入需要不同的过滤链。
func avPlayerVideoPolicy(track mkvTrack, mode string, mp4Compatibility, allowDoviSplit bool) avPlayerVideoOutput {
	switch track.Codec {
	case "hevc":
		switch {
		case needsHLGBase(track, mp4Compatibility):
			return avPlayerVideoOutput{tag: "hvc1", filter: "filter_units=remove_types=62|63"}
		case track.DVProfile == 5 || track.DVProfile == 8 && mode != "hdr10":
			// P5 没有 HDR10 基础层，始终保留杜比视界。
			return avPlayerVideoOutput{tag: "dvh1", dolbyVision: true}
		case track.DVProfile == 7 && mp4Compatibility:
			return avPlayerVideoOutput{tag: "hvc1", filter: "hevc_mp4toannexb,dovi_split=mode=bl"}
		case track.DVProfile == 7 && allowDoviSplit:
			return avPlayerVideoOutput{tag: "hvc1", filter: "dovi_split=mode=bl"}
		default:
			return avPlayerVideoOutput{tag: "hvc1"}
		}
	case "av1":
		return avPlayerVideoOutput{tag: "av01", dolbyVision: track.DVProfile > 0 && mode != "hdr10"}
	default:
		return avPlayerVideoOutput{}
	}
}

// needsHLGBase 判断已知需要从 MP4 提取 HLG 基础层的封装组合。
func needsHLGBase(track mkvTrack, mp4Compatibility bool) bool {
	return mp4Compatibility && track.CodecTag == "hev1" && track.DVProfile == 8 && track.DVCompatID == 4
}

// appendArgs 添加单轨输出参数。容器级 strict 由调用方统一添加。
func (output avPlayerVideoOutput) appendArgs(args []string) []string {
	if output.tag != "" {
		args = append(args, "-tag:v:0", output.tag)
	}
	if output.filter != "" {
		args = append(args, "-bsf:v:0", output.filter)
	}
	return args
}
