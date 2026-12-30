package gallery

import (
	"errors"
	"fmt"
	"math"
)

// Sinh mã QR theo ISO/IEC 18004 — chế độ byte, UTF-8, mức sửa lỗi M hoặc Q.
// Port từ mobile/src/features/share/qr.ts (bản đã được kiểm bằng bộ giải mã độc
// lập) để trang khách vẽ mã VietQR mà không thêm thư viện hay gọi dịch vụ ngoài.
// Chỉ cài đúng phần cần: byte mode, hai mức M/Q, phiên bản 1–40.

type qrECC int

const (
	qrM qrECC = iota
	qrQ
)

type qrCode struct {
	Version int
	Mask    int
	Size    int
	Modules [][]bool // [hàng][cột], true là ô đen
}

const qrMaxVersion = 40
const qrQuietZone = 4

func qrECCCodewords() [2][]int {
	return [2][]int{
		qrM: {0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
			26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28},
		qrQ: {0, 13, 22, 18, 26, 18, 24, 18, 22, 20, 24, 28, 26, 24, 20, 30, 24, 28, 28, 26, 30,
			28, 30, 30, 30, 30, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
	}
}

func qrNumBlocks() [2][]int {
	return [2][]int{
		qrM: {0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
			17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49},
		qrQ: {0, 1, 1, 2, 2, 4, 4, 6, 6, 8, 8, 8, 10, 12, 16, 12, 17, 16, 18, 21, 20,
			23, 23, 25, 27, 29, 34, 34, 35, 38, 40, 43, 45, 48, 51, 53, 56, 59, 62, 65, 68},
	}
}

var qrAlignmentPositions = [][]int{
	{},
	{},
	{6, 18},
	{6, 22},
	{6, 26},
	{6, 30},
	{6, 34},
	{6, 22, 38},
	{6, 24, 42},
	{6, 26, 46},
	{6, 28, 50},
	{6, 30, 54},
	{6, 32, 58},
	{6, 34, 62},
	{6, 26, 46, 66},
	{6, 26, 48, 70},
	{6, 26, 50, 74},
	{6, 30, 54, 78},
	{6, 30, 56, 82},
	{6, 30, 58, 86},
	{6, 34, 62, 90},
	{6, 28, 50, 72, 94},
	{6, 26, 50, 74, 98},
	{6, 30, 54, 78, 102},
	{6, 28, 54, 80, 106},
	{6, 32, 58, 84, 110},
	{6, 30, 58, 86, 114},
	{6, 34, 62, 90, 118},
	{6, 26, 50, 74, 98, 122},
	{6, 30, 54, 78, 102, 126},
	{6, 26, 52, 78, 104, 130},
	{6, 30, 56, 82, 108, 134},
	{6, 34, 60, 86, 112, 138},
	{6, 30, 58, 86, 114, 142},
	{6, 34, 62, 90, 118, 146},
	{6, 30, 54, 78, 102, 126, 150},
	{6, 24, 50, 76, 102, 128, 154},
	{6, 28, 54, 80, 106, 132, 158},
	{6, 32, 58, 84, 110, 136, 162},
	{6, 26, 54, 82, 110, 138, 166},
	{6, 30, 58, 86, 114, 142, 170},
}

func qrECCBits(e qrECC) int {
	if e == qrQ {
		return 3
	}
	return 0
}

var (
	qrGFExp [512]int
	qrGFLog [256]int
)

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		qrGFExp[i] = x
		qrGFLog[x] = i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		qrGFExp[i] = qrGFExp[i-255]
	}
}

func qrGFMul(a, b int) int {
	if a == 0 || b == 0 {
		return 0
	}
	return qrGFExp[qrGFLog[a]+qrGFLog[b]]
}

func qrRawDataModules(version int) int {
	result := (16*version+128)*version + 64
	if version >= 2 {
		numAlign := version/7 + 2
		result -= (25*numAlign-10)*numAlign - 55
		if version >= 7 {
			result -= 36
		}
	}
	return result
}

func qrDataCodewords(version int, ecc qrECC) int {
	raw := qrRawDataModules(version) / 8
	ec := qrECCCodewords()[ecc][version]
	blocks := qrNumBlocks()[ecc][version]
	return raw - ec*blocks
}

func qrCountBits(version int) int {
	if version <= 9 {
		return 8
	}
	return 16
}

func qrFits(bytes, version int, ecc qrECC) bool {
	if bytes >= 1<<qrCountBits(version) {
		return false
	}
	return 4+qrCountBits(version)+bytes*8 <= qrDataCodewords(version, ecc)*8
}

func qrGeneratorPoly(degree int) []int {
	poly := []int{1}
	for i := 0; i < degree; i++ {
		root := qrGFExp[i]
		next := make([]int, len(poly)+1)
		for j, c := range poly {
			next[j] ^= c
			next[j+1] ^= qrGFMul(c, root)
		}
		poly = next
	}
	return poly
}

func qrRSRemainder(data, gen []int) []int {
	degree := len(gen) - 1
	rem := make([]int, degree)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[degree-1] = 0
		if factor != 0 {
			for i := 0; i < degree; i++ {
				rem[i] ^= qrGFMul(gen[i+1], factor)
			}
		}
	}
	return rem
}

func qrAddECCAndInterleave(data []int, version int, ecc qrECC) ([]int, error) {
	ecLen := qrECCCodewords()[ecc][version]
	blocks := qrNumBlocks()[ecc][version]
	total := qrRawDataModules(version) / 8
	shortCount := blocks - total%blocks
	shortTotalLen := total / blocks
	shortDataLen := shortTotalLen - ecLen
	gen := qrGeneratorPoly(ecLen)
	type part struct{ data, ecc []int }
	parts := make([]part, 0, blocks)
	offset := 0
	for i := 0; i < blocks; i++ {
		length := shortDataLen
		if i >= shortCount {
			length++
		}
		if offset+length > len(data) {
			return nil, errors.New("QR: số codeword dữ liệu không khớp phiên bản")
		}
		bd := data[offset : offset+length]
		offset += length
		parts = append(parts, part{bd, qrRSRemainder(bd, gen)})
	}
	if offset != len(data) {
		return nil, errors.New("QR: số codeword dữ liệu không khớp phiên bản")
	}
	out := make([]int, 0, total)
	maxDataLen := shortDataLen
	if blocks > shortCount {
		maxDataLen++
	}
	for i := 0; i < maxDataLen; i++ {
		for _, p := range parts {
			if i < len(p.data) {
				out = append(out, p.data[i])
			}
		}
	}
	for i := 0; i < ecLen; i++ {
		for _, p := range parts {
			out = append(out, p.ecc[i])
		}
	}
	if len(out) != total {
		return nil, errors.New("QR: số codeword sau ghép không khớp")
	}
	return out, nil
}

type qrBitBuffer struct{ bits []int }

func (b *qrBitBuffer) push(value, length int) {
	for i := length - 1; i >= 0; i-- {
		b.bits = append(b.bits, (value>>i)&1)
	}
}

func (b *qrBitBuffer) toBytes() []int {
	out := make([]int, 0, (len(b.bits)+7)/8)
	for i := 0; i < len(b.bits); i += 8 {
		v := 0
		for j := 0; j < 8; j++ {
			v <<= 1
			if i+j < len(b.bits) {
				v |= b.bits[i+j]
			}
		}
		out = append(out, v)
	}
	return out
}

func qrFormatBits(ecc qrECC, mask int) int {
	data := qrECCBits(ecc)<<3 | mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	return ((data << 10) | rem) ^ 0x5412
}

func qrVersionBits(version int) int {
	rem := version
	for i := 0; i < 12; i++ {
		rem = (rem << 1) ^ ((rem >> 11) * 0x1f25)
	}
	return (version << 12) | rem
}

type qrGrid struct {
	modules [][]bool
	fn      [][]bool
}

func qrEmptyGrid(size int) [][]bool {
	g := make([][]bool, size)
	for i := range g {
		g[i] = make([]bool, size)
	}
	return g
}

func qrWriteFormat(set func(row, col int, dark bool), size int, ecc qrECC, mask int) {
	bits := qrFormatBits(ecc, mask)
	bit := func(i int) bool { return (bits>>i)&1 != 0 }
	for i := 0; i <= 5; i++ {
		set(i, 8, bit(i))
	}
	set(7, 8, bit(6))
	set(8, 8, bit(7))
	set(8, 7, bit(8))
	for i := 9; i < 15; i++ {
		set(8, 14-i, bit(i))
	}
	for i := 0; i < 8; i++ {
		set(8, size-1-i, bit(i))
	}
	for i := 8; i < 15; i++ {
		set(size-15+i, 8, bit(i))
	}
	set(size-8, 8, true)
}

func qrDrawFunctionPatterns(version int, ecc qrECC) qrGrid {
	size := version*4 + 17
	modules := qrEmptyGrid(size)
	fn := qrEmptyGrid(size)
	set := func(row, col int, dark bool) {
		if row < 0 || row >= size || col < 0 || col >= size {
			return
		}
		modules[row][col] = dark
		fn[row][col] = true
	}
	for i := 0; i < size; i++ {
		set(6, i, i%2 == 0)
		set(i, 6, i%2 == 0)
	}
	finder := func(cr, cc int) {
		for dr := -4; dr <= 4; dr++ {
			for dc := -4; dc <= 4; dc++ {
				dist := max(qrAbs(dr), qrAbs(dc))
				set(cr+dr, cc+dc, dist != 2 && dist != 4)
			}
		}
	}
	finder(3, 3)
	finder(3, size-4)
	finder(size-4, 3)
	pos := qrAlignmentPositions[version]
	n := len(pos)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if (i == 0 && j == 0) || (i == 0 && j == n-1) || (i == n-1 && j == 0) {
				continue
			}
			cr, cc := pos[i], pos[j]
			for dr := -2; dr <= 2; dr++ {
				for dc := -2; dc <= 2; dc++ {
					set(cr+dr, cc+dc, max(qrAbs(dr), qrAbs(dc)) != 1)
				}
			}
		}
	}
	if version >= 7 {
		bits := qrVersionBits(version)
		for i := 0; i < 18; i++ {
			dark := (bits>>i)&1 != 0
			a := size - 11 + i%3
			b := i / 3
			set(b, a, dark)
			set(a, b, dark)
		}
	}
	qrWriteFormat(set, size, ecc, 0)
	return qrGrid{modules, fn}
}

func qrAbs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func qrDrawCodewords(g qrGrid, codewords []int) {
	size := len(g.modules)
	totalBits := len(codewords) * 8
	bitIndex := 0
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < size; vert++ {
			for j := 0; j < 2; j++ {
				col := right - j
				upward := ((right + 1) & 2) == 0
				row := vert
				if upward {
					row = size - 1 - vert
				}
				if !g.fn[row][col] && bitIndex < totalBits {
					dark := (codewords[bitIndex>>3]>>(7-(bitIndex&7)))&1 != 0
					g.modules[row][col] = dark
					bitIndex++
				}
			}
		}
	}
}

func qrMaskCondition(mask, row, col int) bool {
	switch mask {
	case 0:
		return (row+col)%2 == 0
	case 1:
		return row%2 == 0
	case 2:
		return col%3 == 0
	case 3:
		return (row+col)%3 == 0
	case 4:
		return (row/2+col/3)%2 == 0
	case 5:
		return (row*col)%2+(row*col)%3 == 0
	case 6:
		return ((row*col)%2+(row*col)%3)%2 == 0
	case 7:
		return ((row+col)%2+(row*col)%3)%2 == 0
	}
	return false
}

func qrCountFinderPatterns(h []int) int {
	n := h[1]
	core := n > 0 && h[2] == n && h[3] == n*3 && h[4] == n && h[5] == n
	count := 0
	if core && h[0] >= n*4 && h[6] >= n {
		count++
	}
	if core && h[6] >= n*4 && h[0] >= n {
		count++
	}
	return count
}

func qrAddHistory(run int, history []int, size int) {
	if history[0] == 0 {
		run += size
	}
	copy(history[1:], history[:len(history)-1])
	history[0] = run
}

func qrLinePenalty(get func(i int) bool, size int) int {
	const n1, n3 = 3, 40
	score := 0
	color := get(0)
	run := 1
	history := [7]int{}
	for i := 1; i < size; i++ {
		c := get(i)
		if c == color {
			run++
			if run == 5 {
				score += n1
			} else if run > 5 {
				score++
			}
		} else {
			qrAddHistory(run, history[:], size)
			if !color {
				score += qrCountFinderPatterns(history[:]) * n3
			}
			color = c
			run = 1
		}
	}
	if color {
		qrAddHistory(run, history[:], size)
		run = 0
	}
	qrAddHistory(run+size, history[:], size)
	score += qrCountFinderPatterns(history[:]) * n3
	return score
}

func qrPenaltyScore(m [][]bool) int {
	const n2, n4 = 3, 10
	size := len(m)
	score := 0
	for r := 0; r < size; r++ {
		row := r
		score += qrLinePenalty(func(c int) bool { return m[row][c] }, size)
	}
	for c := 0; c < size; c++ {
		col := c
		score += qrLinePenalty(func(r int) bool { return m[r][col] }, size)
	}
	for r := 0; r < size-1; r++ {
		for c := 0; c < size-1; c++ {
			color := m[r][c]
			if color == m[r][c+1] && color == m[r+1][c] && color == m[r+1][c+1] {
				score += n2
			}
		}
	}
	dark := 0
	for r := range m {
		for _, cell := range m[r] {
			if cell {
				dark++
			}
		}
	}
	total := size * size
	k := int(math.Ceil(float64(qrAbs(dark*20-total*10)) / float64(total)))
	score += (k - 1) * n4
	return score
}

func qrEncode(text string) (qrCode, error) {
	ecc := qrM
	bytes := []byte(text)
	version := 0
	for v := 1; v <= qrMaxVersion; v++ {
		if qrFits(len(bytes), v, ecc) {
			version = v
			break
		}
	}
	if version == 0 {
		return qrCode{}, fmt.Errorf("nội dung quá dài cho mã QR (%d byte)", len(bytes))
	}
	var bits qrBitBuffer
	bits.push(0b0100, 4)
	bits.push(len(bytes), qrCountBits(version))
	for _, b := range bytes {
		bits.push(int(b), 8)
	}
	capacityBits := qrDataCodewords(version, ecc) * 8
	remain := min(4, capacityBits-len(bits.bits))
	bits.push(0, remain)
	if len(bits.bits)%8 != 0 {
		bits.push(0, 8-len(bits.bits)%8)
	}
	data := bits.toBytes()
	dataLen := capacityBits / 8
	padStart := len(data)
	for i := padStart; i < dataLen; i++ {
		if (i-padStart)%2 == 0 {
			data = append(data, 0xec)
		} else {
			data = append(data, 0x11)
		}
	}
	codewords, err := qrAddECCAndInterleave(data, version, ecc)
	if err != nil {
		return qrCode{}, err
	}
	grid := qrDrawFunctionPatterns(version, ecc)
	qrDrawCodewords(grid, codewords)
	bestMask, bestScore := 0, math.MaxInt
	var best [][]bool
	for mask := 0; mask < 8; mask++ {
		cand := make([][]bool, len(grid.modules))
		for r := range grid.modules {
			cand[r] = make([]bool, len(grid.modules[r]))
			for c := range grid.modules[r] {
				v := grid.modules[r][c]
				if !grid.fn[r][c] && qrMaskCondition(mask, r, c) {
					v = !v
				}
				cand[r][c] = v
			}
		}
		set := func(row, col int, dark bool) { cand[row][col] = dark }
		qrWriteFormat(set, len(cand), ecc, mask)
		if s := qrPenaltyScore(cand); s < bestScore {
			bestScore, bestMask, best = s, mask, cand
		}
	}
	return qrCode{Version: version, Mask: bestMask, Size: len(best), Modules: best}, nil
}
