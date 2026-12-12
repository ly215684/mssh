package session

import (
	"regexp"
	"strconv"
	"strings"
)

// ScreenBuffer 是轻量 VT 屏幕模拟：只实现常见的定位 / 清屏 / 换行，
// 用于 top / vim 等全屏程序的纯文本快照（与旧版行为一致）。
type ScreenBuffer struct {
	cols  int
	rows  int
	cells [][]rune
	row   int
	col   int

	esc    int // 0=普通 1=ESC 2=CSI 3=OSC
	csiBuf string
	// oscEsc 表示 OSC 序列中遇到 ESC，等待后续 `\` 结束
	oscEsc bool
}

// NewScreenBuffer 创建指定尺寸的空白屏幕。
func NewScreenBuffer(cols, rows int) *ScreenBuffer {
	s := &ScreenBuffer{cols: cols, rows: rows}
	s.clear()
	return s
}

func (s *ScreenBuffer) blank() [][]rune {
	cells := make([][]rune, s.rows)
	for i := range cells {
		cells[i] = blankRow(s.cols)
	}
	return cells
}

func blankRow(cols int) []rune {
	row := make([]rune, cols)
	for i := range row {
		row[i] = ' '
	}
	return row
}

func (s *ScreenBuffer) clear() {
	s.cells = s.blank()
	s.row = 0
	s.col = 0
}

func (s *ScreenBuffer) scroll() {
	s.cells = append(s.cells[1:], blankRow(s.cols))
	s.row = s.rows - 1
}

func (s *ScreenBuffer) clamp() {
	if s.row < 0 {
		s.row = 0
	}
	if s.row >= s.rows {
		s.scroll()
	}
	if s.col < 0 {
		s.col = 0
	}
	if s.col >= s.cols {
		s.col = s.cols - 1
	}
}

func (s *ScreenBuffer) putChar(ch rune) {
	switch ch {
	case '\r':
		s.col = 0
		return
	case '\n':
		s.row++
		s.col = 0
		if s.row >= s.rows {
			s.scroll()
		}
		return
	case '\b':
		if s.col > 0 {
			s.col--
		}
		return
	case '\t':
		next := s.col + (8 - s.col%8)
		if next > s.cols-1 {
			next = s.cols - 1
		}
		s.col = next
		return
	}
	// 其余控制字符（含 BEL）忽略
	if ch < ' ' {
		return
	}

	s.cells[s.row][s.col] = ch
	s.col++
	if s.col >= s.cols {
		s.col = 0
		s.row++
		if s.row >= s.rows {
			s.scroll()
		}
	}
}

// parseCSINums 解析 CSI 参数；缺失/非法参数记为 -1（对应 JS 的 NaN）。
func parseCSINums(params string) []int {
	cleaned := strings.NewReplacer("?", "", "<", "", ">", "").Replace(params)
	parts := strings.Split(cleaned, ";")
	nums := make([]int, len(parts))
	for i, p := range parts {
		if p == "" {
			nums[i] = -1
			continue
		}
		v, err := strconv.Atoi(p)
		if err != nil {
			nums[i] = -1
			continue
		}
		nums[i] = v
	}
	return nums
}

func (s *ScreenBuffer) applyCSI(final rune, params string) {
	priv := strings.HasPrefix(params, "?")
	nums := parseCSINums(params)
	n := func(i, def int) int {
		if i < len(nums) && nums[i] > 0 {
			return nums[i]
		}
		return def
	}
	mode := func() int {
		if len(nums) > 0 && nums[0] >= 0 {
			return nums[0]
		}
		return 0
	}

	switch final {
	case 'H', 'f':
		s.row = n(0, 1) - 1
		s.col = n(1, 1) - 1
		s.clamp()
	case 'A':
		s.row -= n(0, 1)
		s.clamp()
	case 'B':
		s.row += n(0, 1)
		s.clamp()
	case 'C':
		s.col += n(0, 1)
		s.clamp()
	case 'D':
		s.col -= n(0, 1)
		s.clamp()
	case 'G':
		s.col = n(0, 1) - 1
		s.clamp()
	case 'd':
		s.row = n(0, 1) - 1
		s.clamp()
	case 'J':
		if m := mode(); m == 2 || m == 3 {
			s.clear()
		} else {
			for c := s.col; c < s.cols; c++ {
				s.cells[s.row][c] = ' '
			}
			for r := s.row + 1; r < s.rows; r++ {
				s.cells[r] = blankRow(s.cols)
			}
		}
	case 'K':
		switch mode() {
		case 2:
			s.cells[s.row] = blankRow(s.cols)
		case 1:
			for c := 0; c <= s.col && c < s.cols; c++ {
				s.cells[s.row][c] = ' '
			}
		default:
			for c := s.col; c < s.cols; c++ {
				s.cells[s.row][c] = ' '
			}
		}
	case 'h', 'l':
		// 备用屏切换（top / vim 等）：进入或退出时清屏，避免两屏内容叠加
		if priv {
			for _, v := range nums {
				if v == 47 || v == 1047 || v == 1049 {
					s.clear()
					break
				}
			}
		}
	}
}

// Feed 喂入一段终端输出（含 ANSI 控制序列）。
func (s *ScreenBuffer) Feed(data string) {
	for _, ch := range data {
		switch s.esc {
		case 3: // OSC
			if s.oscEsc && ch == '\\' {
				s.esc = 0
				s.oscEsc = false
			} else if ch == '\x07' {
				s.esc = 0
				s.oscEsc = false
			} else {
				s.oscEsc = ch == '\x1b'
			}
			continue
		case 1: // ESC
			switch ch {
			case '[':
				s.esc = 2
				s.csiBuf = ""
			case ']':
				s.esc = 3
				s.oscEsc = false
			default:
				s.esc = 0
			}
			continue
		case 2: // CSI
			if ch >= '@' && ch <= '~' {
				s.applyCSI(ch, s.csiBuf)
				s.esc = 0
				s.csiBuf = ""
			} else {
				s.csiBuf += string(ch)
			}
			continue
		}
		if ch == '\x1b' {
			s.esc = 1
			continue
		}
		s.putChar(ch)
	}
}

// Snapshot 返回当前屏幕的纯文本（去掉行尾空白与尾部空行）。
func (s *ScreenBuffer) Snapshot() string {
	lines := make([]string, len(s.cells))
	for i, row := range s.cells {
		lines[i] = strings.TrimRight(string(row), " ")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

var (
	// OSC：ESC ] ... BEL 或 ESC \
	ansiOSC = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	// CSI：ESC [ 参数 终止符
	ansiCSI = regexp.MustCompile(`\x1b\[[0-9;?<>]*[ -/]*[@-~]`)
	// 其余单字符 ESC 序列
	ansiOther = regexp.MustCompile(`[\x1b-\x1f]`)
)

// toPlainText 去掉 ANSI/控制序列，并处理 \r 覆盖语义，返回可读纯文本。
func toPlainText(raw string) string {
	noAnsi := ansiOther.ReplaceAllString(ansiCSI.ReplaceAllString(ansiOSC.ReplaceAllString(raw, ""), ""), "")

	lines := strings.Split(noAnsi, "\n")
	for i, line := range lines {
		// 回车覆盖：同一行多次 \r 时后段覆盖前段（0 表示 JS 稀疏数组的空洞）
		var rendered []rune
		for _, seg := range strings.Split(line, "\r") {
			for j, ch := range []rune(seg) {
				if ch < ' ' {
					continue
				}
				for len(rendered) <= j {
					rendered = append(rendered, 0)
				}
				rendered[j] = ch
			}
		}
		var b strings.Builder
		for _, ch := range rendered {
			if ch != 0 {
				b.WriteRune(ch)
			}
		}
		lines[i] = strings.TrimRight(b.String(), " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), " ")
}
