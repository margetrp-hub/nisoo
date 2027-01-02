package relaye2e

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Pure-Go zero-dependency ISO/IEC 18004 Byte-mode QR Code encoder (ECC Level L, Versions 1..12).
// Produces crisp offline SVG & data:image/svg+xml;base64 URIs scannable by any phone camera.

type qrVersionSpec struct {
	version       int
	totalBytes    int
	ecPerBlock    int
	g1Blocks      int
	g1DataBytes   int
	g2Blocks      int
	g2DataBytes   int
	alignCenters  []int
}

// ISO/IEC 18004 Table 9 — ECC Level L parameters for Versions 1..12 (up to 367 byte payload).
var qrVersionsL = []qrVersionSpec{
	{1, 26, 7, 1, 19, 0, 0, nil},
	{2, 44, 10, 1, 34, 0, 0, []int{6, 18}},
	{3, 70, 15, 1, 55, 0, 0, []int{6, 22}},
	{4, 100, 20, 1, 80, 0, 0, []int{6, 26}},
	{5, 134, 26, 1, 108, 0, 0, []int{6, 30}},
	{6, 172, 18, 2, 68, 0, 0, []int{6, 34}},
	{7, 196, 20, 2, 78, 0, 0, []int{6, 22, 38}},
	{8, 242, 24, 2, 97, 0, 0, []int{6, 24, 42}},
	{9, 292, 30, 2, 116, 0, 0, []int{6, 26, 46}},
	{10, 346, 18, 2, 68, 2, 69, []int{6, 28, 50}},
	{11, 404, 20, 4, 81, 0, 0, []int{6, 30, 54}},
	{12, 466, 24, 2, 92, 2, 93, []int{6, 32, 58}},
}

// QRMatrix represents a rendered square QR symbol.
type QRMatrix struct {
	Version int
	Size    int
	Modules [][]bool // [row][col] true = dark
}

func (s qrVersionSpec) dataCapacityBytes() int {
	return s.g1Blocks*s.g1DataBytes + s.g2Blocks*s.g2DataBytes
}

func (s qrVersionSpec) maxPayloadBytes() int {
	// Byte mode header: 4 bits mode + (8 or 16) bits length
	headerBits := 12
	if s.version >= 10 {
		headerBits = 20
	}
	return (s.dataCapacityBytes()*8 - headerBits) / 8
}

// EncodeQR encodes raw text in ISO/IEC 18004 Byte mode (ECC Level L, Versions 1..12).
func EncodeQR(text string) (*QRMatrix, error) {
	payload := []byte(text)
	if len(payload) == 0 {
		return nil, errors.New("qr: empty payload")
	}
	var spec *qrVersionSpec
	for i := range qrVersionsL {
		if len(payload) <= qrVersionsL[i].maxPayloadBytes() {
			spec = &qrVersionsL[i]
			break
		}
	}
	if spec == nil {
		return nil, fmt.Errorf("qr: payload too large (%d bytes, max %d)", len(payload), qrVersionsL[len(qrVersionsL)-1].maxPayloadBytes())
	}

	dataCodewords := buildByteDataCodewords(payload, *spec)
	allCodewords := interleaveWithECC(dataCodewords, *spec)

	size := 17 + 4*spec.version
	isFunc := make([][]bool, size)
	base := make([][]bool, size)
	for r := 0; r < size; r++ {
		isFunc[r] = make([]bool, size)
		base[r] = make([]bool, size)
	}

	placeFunctionPatterns(base, isFunc, *spec)
	placeDataBits(base, isFunc, allCodewords)

	// Evaluate all 8 standard masks and pick the lowest penalty.
	bestPenalty := 1 << 30
	var best [][]bool
	for mask := 0; mask < 8; mask++ {
		cand := cloneGrid(base)
		applyMask(cand, isFunc, mask)
		placeFormatBits(cand, mask) // ECC L = 01
		if spec.version >= 7 {
			placeVersionBits(cand, spec.version)
		}
		p := evaluatePenalty(cand)
		if p < bestPenalty {
			bestPenalty = p
			best = cand
		}
	}

	return &QRMatrix{Version: spec.version, Size: size, Modules: best}, nil
}

// RenderQRSVG renders a clean quiet-zone SVG string for a pairing URI.
func RenderQRSVG(text string) (string, error) {
	m, err := EncodeQR(text)
	if err != nil {
		return "", err
	}
	const quiet = 3
	dim := m.Size + quiet*2
	var b strings.Builder
	b.Grow(m.Size * m.Size * 6)
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="220" height="220" shape-rendering="crispEdges">`, dim, dim)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#ffffff"/>`, dim, dim)
	b.WriteString(`<path fill="#111318" d="`)
	for r := 0; r < m.Size; r++ {
		for c := 0; c < m.Size; c++ {
			if m.Modules[r][c] {
				fmt.Fprintf(&b, "M%d,%dh1v1h-1z", c+quiet, r+quiet)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

// RenderQRSVGDataURI returns a ready-to-bind data:image/svg+xml;base64 URI.
func RenderQRSVGDataURI(text string) (string, error) {
	svg, err := RenderQRSVG(text)
	if err != nil {
		return "", err
	}
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg)), nil
}

func buildByteDataCodewords(payload []byte, spec qrVersionSpec) []byte {
	capBytes := spec.dataCapacityBytes()
	bits := make([]byte, 0, capBytes*8)
	appendBits := func(val, width int) {
		for i := width - 1; i >= 0; i-- {
			bits = append(bits, byte((val>>i)&1))
		}
	}
	// Mode indicator: Byte = 0100
	appendBits(0b0100, 4)
	if spec.version >= 10 {
		appendBits(len(payload), 16)
	} else {
		appendBits(len(payload), 8)
	}
	for _, bt := range payload {
		appendBits(int(bt), 8)
	}
	// Terminator (up to 4 zero bits)
	rem := capBytes*8 - len(bits)
	if rem > 4 {
		rem = 4
	}
	appendBits(0, rem)
	// Pad to byte boundary
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}
	out := make([]byte, 0, capBytes)
	for i := 0; i < len(bits); i += 8 {
		var bt byte
		for j := 0; j < 8; j++ {
			bt = (bt << 1) | bits[i+j]
		}
		out = append(out, bt)
	}
	// Standard pad bytes 0xEC, 0x11 alternating
	pads := [2]byte{0xEC, 0x11}
	for i := 0; len(out) < capBytes; i++ {
		out = append(out, pads[i%2])
	}
	return out
}

func gfMul(a, b byte) byte {
	var res byte
	for b > 0 {
		if b&1 != 0 {
			res ^= a
		}
		hi := a & 0x80
		a <<= 1
		if hi != 0 {
			a ^= 0x1D // primitive poly x^8 + x^4 + x^3 + x^2 + 1 (0x11D)
		}
		b >>= 1
	}
	return res
}

func rsGeneratorPoly(degree int) []byte {
	poly := []byte{1}
	root := byte(1)
	for i := 0; i < degree; i++ {
		next := make([]byte, len(poly)+1)
		for j := range poly {
			next[j] ^= poly[j]
			next[j+1] ^= gfMul(poly[j], root)
		}
		poly = next
		root = gfMul(root, 2)
	}
	return poly
}

func rsComputeECC(data []byte, ecLen int) []byte {
	gen := rsGeneratorPoly(ecLen)
	rem := make([]byte, ecLen)
	for _, bt := range data {
		factor := bt ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		for j := 0; j < ecLen; j++ {
			rem[j] ^= gfMul(gen[j+1], factor)
		}
	}
	return rem
}

func interleaveWithECC(data []byte, spec qrVersionSpec) []byte {
	numBlocks := spec.g1Blocks + spec.g2Blocks
	dataBlocks := make([][]byte, 0, numBlocks)
	ecBlocks := make([][]byte, 0, numBlocks)
	offset := 0
	for i := 0; i < spec.g1Blocks; i++ {
		blk := data[offset : offset+spec.g1DataBytes]
		offset += spec.g1DataBytes
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, rsComputeECC(blk, spec.ecPerBlock))
	}
	for i := 0; i < spec.g2Blocks; i++ {
		blk := data[offset : offset+spec.g2DataBytes]
		offset += spec.g2DataBytes
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, rsComputeECC(blk, spec.ecPerBlock))
	}

	maxData := spec.g1DataBytes
	if spec.g2DataBytes > maxData {
		maxData = spec.g2DataBytes
	}
	out := make([]byte, 0, spec.totalBytes)
	for i := 0; i < maxData; i++ {
		for _, blk := range dataBlocks {
			if i < len(blk) {
				out = append(out, blk[i])
			}
		}
	}
	for i := 0; i < spec.ecPerBlock; i++ {
		for _, blk := range ecBlocks {
			out = append(out, blk[i])
		}
	}
	return out
}

func placeFunctionPatterns(grid, isFunc [][]bool, spec qrVersionSpec) {
	size := len(grid)
	setFunc := func(r, c int, dark bool) {
		if r >= 0 && r < size && c >= 0 && c < size {
			grid[r][c] = dark
			isFunc[r][c] = true
		}
	}
	placeFinder := func(top, left int) {
		for dr := -1; dr <= 7; dr++ {
			for dc := -1; dc <= 7; dc++ {
				r, c := top+dr, left+dc
				if r < 0 || r >= size || c < 0 || c >= size {
					continue
				}
				dark := false
				if dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6 {
					if dr == 0 || dr == 6 || dc == 0 || dc == 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4) {
						dark = true
					}
				}
				setFunc(r, c, dark)
			}
		}
	}
	placeFinder(0, 0)
	placeFinder(0, size-7)
	placeFinder(size-7, 0)

	// Timing patterns
	for i := 8; i < size-8; i++ {
		setFunc(6, i, i%2 == 0)
		setFunc(i, 6, i%2 == 0)
	}

	// Alignment patterns
	for _, r0 := range spec.alignCenters {
		for _, c0 := range spec.alignCenters {
			if isFunc[r0][c0] {
				continue
			}
			for dr := -2; dr <= 2; dr++ {
				for dc := -2; dc <= 2; dc++ {
					dark := dr == -2 || dr == 2 || dc == -2 || dc == 2 || (dr == 0 && dc == 0)
					setFunc(r0+dr, c0+dc, dark)
				}
			}
		}
	}

	// Reserve format info areas
	for i := 0; i <= 8; i++ {
		if i != 6 {
			isFunc[8][i] = true
			isFunc[i][8] = true
		}
	}
	for i := 0; i < 8; i++ {
		isFunc[8][size-1-i] = true
	}
	for i := 0; i < 7; i++ {
		isFunc[size-1-i][8] = true
	}
	// Fixed dark module
	setFunc(4*spec.version+9, 8, true)

	// Reserve version info areas for v >= 7
	if spec.version >= 7 {
		for i := 0; i < 6; i++ {
			for j := 0; j < 3; j++ {
				isFunc[i][size-11+j] = true
				isFunc[size-11+j][i] = true
			}
		}
	}
}

func placeDataBits(grid, isFunc [][]bool, codewords []byte) {
	size := len(grid)
	bitIdx := 0
	totalBits := len(codewords) * 8
	upward := true
	for col := size - 1; col >= 1; col -= 2 {
		if col == 6 {
			col = 5
		}
		for i := 0; i < size; i++ {
			r := i
			if upward {
				r = size - 1 - i
			}
			for dx := 0; dx < 2; dx++ {
				c := col - dx
				if isFunc[r][c] {
					continue
				}
				var dark bool
				if bitIdx < totalBits {
					dark = ((codewords[bitIdx/8] >> uint(7-(bitIdx%8))) & 1) != 0
					bitIdx++
				}
				grid[r][c] = dark
			}
		}
		upward = !upward
	}
}

func applyMask(grid, isFunc [][]bool, mask int) {
	size := len(grid)
	for r := 0; r < size; r++ {
		for c := 0; c < size; c++ {
			if isFunc[r][c] {
				continue
			}
			var invert bool
			switch mask {
			case 0:
				invert = (r+c)%2 == 0
			case 1:
				invert = r%2 == 0
			case 2:
				invert = c%3 == 0
			case 3:
				invert = (r+c)%3 == 0
			case 4:
				invert = (r/2+c/3)%2 == 0
			case 5:
				invert = (r*c)%2+(r*c)%3 == 0
			case 6:
				invert = ((r*c)%2+(r*c)%3)%2 == 0
			case 7:
				invert = ((r+c)%2+(r*c)%3)%2 == 0
			}
			if invert {
				grid[r][c] = !grid[r][c]
			}
		}
	}
}

func placeFormatBits(grid [][]bool, mask int) {
	// ECC Level L = 01
	data := (0b01 << 3) | (mask & 0x7)
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	bits := ((data << 10) | rem) ^ 0x5412
	size := len(grid)
	bit := func(i int) bool { return ((bits >> uint(i)) & 1) != 0 }

	// Top-left horizontal & vertical
	for i := 0; i <= 5; i++ {
		grid[8][i] = bit(14 - i)
	}
	grid[8][7] = bit(8)
	grid[8][8] = bit(7)
	grid[7][8] = bit(6)
	for i := 0; i <= 5; i++ {
		grid[5-i][8] = bit(5 - i)
	}
	// Bottom-left vertical & top-right horizontal
	for i := 0; i <= 6; i++ {
		grid[size-1-i][8] = bit(14 - i)
	}
	for i := 0; i <= 7; i++ {
		grid[8][size-8+i] = bit(7 - i)
	}
}

func placeVersionBits(grid [][]bool, version int) {
	rem := version
	for i := 0; i < 12; i++ {
		rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
	}
	bits := (version << 12) | rem
	size := len(grid)
	for i := 0; i < 18; i++ {
		dark := ((bits >> uint(i)) & 1) != 0
		r := i / 3
		c := size - 11 + (i % 3)
		grid[r][c] = dark
		grid[c][r] = dark
	}
}

func cloneGrid(src [][]bool) [][]bool {
	out := make([][]bool, len(src))
	for i := range src {
		out[i] = append([]bool(nil), src[i]...)
	}
	return out
}

func evaluatePenalty(grid [][]bool) int {
	size := len(grid)
	penalty := 0
	// Rule 1: adjacent modules in row/col of same color
	for r := 0; r < size; r++ {
		run := 1
		for c := 1; c < size; c++ {
			if grid[r][c] == grid[r][c-1] {
				run++
				if run == 5 {
					penalty += 3
				} else if run > 5 {
					penalty++
				}
			} else {
				run = 1
			}
		}
	}
	for c := 0; c < size; c++ {
		run := 1
		for r := 1; r < size; r++ {
			if grid[r][c] == grid[r-1][c] {
				run++
				if run == 5 {
					penalty += 3
				} else if run > 5 {
					penalty++
				}
			} else {
				run = 1
			}
		}
	}
	// Rule 2: 2x2 blocks of same color
	for r := 0; r < size-1; r++ {
		for c := 0; c < size-1; c++ {
			v := grid[r][c]
			if grid[r][c+1] == v && grid[r+1][c] == v && grid[r+1][c+1] == v {
				penalty += 3
			}
		}
	}
	// Rule 4: dark/light balance
	dark := 0
	for r := 0; r < size; r++ {
		for c := 0; c < size; c++ {
			if grid[r][c] {
				dark++
			}
		}
	}
	pct := (dark * 100) / (size * size)
	diff := pct - 50
	if diff < 0 {
		diff = -diff
	}
	penalty += (diff / 5) * 10
	return penalty
}
