package session

// decoder 是增量 UTF-8 解码器：SSH 数据包可能把多字节字符截断在边界上，
// 与 Node 的 StringDecoder 一致，把不完整的尾部留下与下一包拼接后再解码。
type decoder struct {
	rest []byte
}

// Write 追加一段字节并返回可安全解码的最长前缀。
func (d *decoder) Write(p []byte) string {
	if len(p) == 0 {
		return ""
	}
	d.rest = append(d.rest, p...)
	cut := len(d.rest)
	// 从末尾向前最多回看 3 个字节，判断末尾是否为被截断的多字节序列
	for back := 1; back <= 3 && back <= len(d.rest); back++ {
		b := d.rest[cut-back]
		if b < 0x80 {
			break // ASCII，序列完整
		}
		if b >= 0xC0 { // 多字节序列的起始字节
			if seqLen(b) > back {
				cut -= back // 序列不完整，留到下次
			}
			break
		}
		// 0x80..0xBF 为续字节，继续向前回看
	}
	out := string(d.rest[:cut])
	if cut < len(d.rest) {
		d.rest = append(d.rest[:0], d.rest[cut:]...)
	} else {
		d.rest = d.rest[:0]
	}
	return out
}

// End 返回剩余字节（用于通道结束时冲刷）。
func (d *decoder) End() string {
	out := string(d.rest)
	d.rest = nil
	return out
}

// seqLen 返回 UTF-8 起始字节对应的序列长度；非法起始字节返回 0。
func seqLen(b byte) int {
	switch {
	case b < 0xC0:
		return 0
	case b < 0xE0:
		return 2
	case b < 0xF0:
		return 3
	case b < 0xF8:
		return 4
	default:
		return 0
	}
}
