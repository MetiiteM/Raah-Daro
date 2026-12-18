package panel

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

type qrECCLevelSpec struct {
	version      int
	ecPerBlock   int
	numBlocksG1  int
	dataPerBlkG1 int
	numBlocksG2  int
	dataPerBlkG2 int
}

// ISO/IEC 18004 Table 9 — ECC Level L parameters for QR Versions 1..12.
var qrVersionsL = []qrECCLevelSpec{
	{version: 1, ecPerBlock: 7, numBlocksG1: 1, dataPerBlkG1: 19},
	{version: 2, ecPerBlock: 10, numBlocksG1: 1, dataPerBlkG1: 34},
	{version: 3, ecPerBlock: 15, numBlocksG1: 1, dataPerBlkG1: 55},
	{version: 4, ecPerBlock: 20, numBlocksG1: 1, dataPerBlkG1: 80},
	{version: 5, ecPerBlock: 26, numBlocksG1: 1, dataPerBlkG1: 108},
	{version: 6, ecPerBlock: 18, numBlocksG1: 2, dataPerBlkG1: 68},
	{version: 7, ecPerBlock: 20, numBlocksG1: 2, dataPerBlkG1: 78},
	{version: 8, ecPerBlock: 24, numBlocksG1: 2, dataPerBlkG1: 97},
	{version: 9, ecPerBlock: 30, numBlocksG1: 2, dataPerBlkG1: 116},
	{version: 10, ecPerBlock: 18, numBlocksG1: 2, dataPerBlkG1: 68, numBlocksG2: 2, dataPerBlkG2: 69},
	{version: 11, ecPerBlock: 20, numBlocksG1: 4, dataPerBlkG1: 81},
	{version: 12, ecPerBlock: 24, numBlocksG1: 2, dataPerBlkG1: 92, numBlocksG2: 2, dataPerBlkG2: 93},
}

// QRCode holds a rendered QR matrix (true = dark module, false = light module).
type QRCode struct {
	Version int
	Size    int
	Modules [][]bool
}

// EncodeQR encodes arbitrary bytes (typically an otpauth:// URI or URL) as a QR code using Byte mode and ECC Level L.
func EncodeQR(text string) (*QRCode, error) {
	if text == "" {
		return nil, errors.New("cannot encode empty QR payload")
	}
	payload := []byte(text)

	spec, err := selectQRVersionL(len(payload))
	if err != nil {
		return nil, err
	}

	totalDataCodewords := spec.numBlocksG1*spec.dataPerBlkG1 + spec.numBlocksG2*spec.dataPerBlkG2
	dataBits := encodeByteSegmentBits(payload, spec.version, totalDataCodewords)
	allCodewords := buildErrorCorrectedCodewords(dataBits, spec)

	size := 4*spec.version + 17
	grid := make([][]bool, size)
	isFunc := make([][]bool, size)
	for y := 0; y < size; y++ {
		grid[y] = make([]bool, size)
		isFunc[y] = make([]bool, size)
	}

	drawFunctionPatterns(grid, isFunc, spec.version, size)
	drawCodewords(grid, isFunc, allCodewords, size)

	// Pick mask 0..7 with lowest ISO 18004 penalty score.
	bestMask := 0
	bestPenalty := 1 << 30
	for m := 0; m < 8; m++ {
		applyMask(grid, isFunc, size, m)
		drawFormatBits(grid, isFunc, size, m)
		p := scorePenalty(grid, size)
		if p < bestPenalty {
			bestPenalty = p
			bestMask = m
		}
		applyMask(grid, isFunc, size, m) // revert
	}

	applyMask(grid, isFunc, size, bestMask)
	drawFormatBits(grid, isFunc, size, bestMask)

	return &QRCode{
		Version: spec.version,
		Size:    size,
		Modules: grid,
	}, nil
}

// RenderQRSvg returns a crisp standalone SVG image of the QR code with white quiet zone.
func RenderQRSvg(text string) (string, error) {
	qr, err := EncodeQR(text)
	if err != nil {
		return "", err
	}
	const quiet = 2
	total := qr.Size + quiet*2
	var path bytes.Buffer
	for y := 0; y < qr.Size; y++ {
		for x := 0; x < qr.Size; x++ {
			if qr.Modules[y][x] {
				fmt.Fprintf(&path, "M%d,%dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="184" height="184" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#ffffff"/><path d="%s" fill="#090b10"/></svg>`,
		total, total, total, total, path.String()), nil
}

// RenderQRDataURI returns a safe data:image/svg+xml;base64,... URI for use in <img> elements under strict CSP.
func RenderQRDataURI(text string) (string, error) {
	svg, err := RenderQRSvg(text)
	if err != nil {
		return "", err
	}
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg)), nil
}

// RenderQRTerminalUTF8 renders the QR code as compact UTF-8 half-block characters for interactive SSH terminals.
// When ansiColor is true, dark modules are drawn in black on an explicit white ANSI background for reliable camera scanning.
func RenderQRTerminalUTF8(text string, ansiColor bool) (string, error) {
	qr, err := EncodeQR(text)
	if err != nil {
		return "", err
	}
	const quiet = 2
	total := qr.Size + quiet*2

	at := func(x, y int) bool {
		qx := x - quiet
		qy := y - quiet
		if qx < 0 || qy < 0 || qx >= qr.Size || qy >= qr.Size {
			return false
		}
		return qr.Modules[qy][qx]
	}

	var out strings.Builder
	for y := 0; y < total; y += 2 {
		if ansiColor {
			out.WriteString("\x1b[47;30m")
		}
		for x := 0; x < total; x++ {
			topDark := at(x, y)
			botDark := y+1 < total && at(x, y+1)

			if ansiColor {
				// Foreground = black (dark module), Background = white (light module)
				switch {
				case topDark && botDark:
					out.WriteRune('█')
				case topDark && !botDark:
					out.WriteRune('▀')
				case !topDark && botDark:
					out.WriteRune('▄')
				default:
					out.WriteRune(' ')
				}
			} else {
				// Plain monochrome terminal: render light modules as bright block █ and dark modules as space
				switch {
				case !topDark && !botDark:
					out.WriteRune('█')
				case !topDark && botDark:
					out.WriteRune('▀')
				case topDark && !botDark:
					out.WriteRune('▄')
				default:
					out.WriteRune(' ')
				}
			}
		}
		if ansiColor {
			out.WriteString("\x1b[0m")
		}
		out.WriteByte('\n')
	}
	return out.String(), nil
}

func selectQRVersionL(payloadLen int) (qrECCLevelSpec, error) {
	for _, spec := range qrVersionsL {
		capCodewords := spec.numBlocksG1*spec.dataPerBlkG1 + spec.numBlocksG2*spec.dataPerBlkG2
		charCountBits := 8
		if spec.version >= 10 {
			charCountBits = 16
		}
		overheadBits := 4 + charCountBits
		neededBits := overheadBits + payloadLen*8
		if neededBits <= capCodewords*8 {
			return spec, nil
		}
	}
	return qrECCLevelSpec{}, fmt.Errorf("QR payload too long (%d bytes; max 367 bytes supported)", payloadLen)
}

type bitWriter struct {
	bytes []byte
	nbits int
}

func (bw *bitWriter) appendBits(val uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		bit := (val >> uint(i)) & 1
		if bw.nbits%8 == 0 {
			bw.bytes = append(bw.bytes, 0)
		}
		if bit == 1 {
			bw.bytes[len(bw.bytes)-1] |= 1 << uint(7-(bw.nbits%8))
		}
		bw.nbits++
	}
}

func encodeByteSegmentBits(payload []byte, version, dataCodewords int) []byte {
	var bw bitWriter
	bw.appendBits(0b0100, 4) // Byte mode indicator
	countBits := 8
	if version >= 10 {
		countBits = 16
	}
	bw.appendBits(uint32(len(payload)), countBits)
	for _, b := range payload {
		bw.appendBits(uint32(b), 8)
	}

	capBits := dataCodewords * 8
	term := capBits - bw.nbits
	if term > 4 {
		term = 4
	}
	if term > 0 {
		bw.appendBits(0, term)
	}
	for bw.nbits%8 != 0 {
		bw.appendBits(0, 1)
	}
	padBytes := []byte{0xEC, 0x11}
	for i := 0; len(bw.bytes) < dataCodewords; i++ {
		bw.bytes = append(bw.bytes, padBytes[i%2])
	}
	return bw.bytes
}

func gfMultiply(x, y byte) byte {
	var z int
	for i := 7; i >= 0; i-- {
		z = (z << 1) ^ ((z >> 7) * 0x11D)
		z ^= int((y>>uint(i))&1) * int(x)
	}
	return byte(z)
}

func rsGeneratorPoly(degree int) []byte {
	poly := make([]byte, degree)
	poly[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := 0; j < degree; j++ {
			poly[j] = gfMultiply(poly[j], root)
			if j+1 < degree {
				poly[j] ^= poly[j+1]
			}
		}
		root = gfMultiply(root, 0x02)
	}
	return poly
}

func rsComputeRemainder(data, gen []byte) []byte {
	rem := make([]byte, len(gen))
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[len(rem)-1] = 0
		for i, coef := range gen {
			rem[i] ^= gfMultiply(coef, factor)
		}
	}
	return rem
}

func buildErrorCorrectedCodewords(data []byte, spec qrECCLevelSpec) []byte {
	gen := rsGeneratorPoly(spec.ecPerBlock)
	totalBlocks := spec.numBlocksG1 + spec.numBlocksG2
	blocks := make([][]byte, totalBlocks)
	eccs := make([][]byte, totalBlocks)

	off := 0
	maxDataLen := spec.dataPerBlkG1
	if spec.dataPerBlkG2 > maxDataLen {
		maxDataLen = spec.dataPerBlkG2
	}
	for i := 0; i < totalBlocks; i++ {
		dLen := spec.dataPerBlkG1
		if i >= spec.numBlocksG1 {
			dLen = spec.dataPerBlkG2
		}
		blk := make([]byte, dLen)
		copy(blk, data[off:off+dLen])
		off += dLen
		blocks[i] = blk
		eccs[i] = rsComputeRemainder(blk, gen)
	}

	out := make([]byte, 0, len(data)+totalBlocks*spec.ecPerBlock)
	for col := 0; col < maxDataLen; col++ {
		for i := 0; i < totalBlocks; i++ {
			if col < len(blocks[i]) {
				out = append(out, blocks[i][col])
			}
		}
	}
	for col := 0; col < spec.ecPerBlock; col++ {
		for i := 0; i < totalBlocks; i++ {
			out = append(out, eccs[i][col])
		}
	}
	return out
}

func setFunctionModule(grid, isFunc [][]bool, x, y int, isDark bool) {
	grid[y][x] = isDark
	isFunc[y][x] = true
}

func drawFinderPattern(grid, isFunc [][]bool, cx, cy, size int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			x, y := cx+dx, cy+dy
			if x < 0 || y < 0 || x >= size || y >= size {
				continue
			}
			dist := dx
			if dist < 0 {
				dist = -dist
			}
			ay := dy
			if ay < 0 {
				ay = -ay
			}
			if ay > dist {
				dist = ay
			}
			dark := dist != 2 && dist != 4
			setFunctionModule(grid, isFunc, x, y, dark)
		}
	}
}

func alignmentPatternCenters(version int) []int {
	if version <= 1 {
		return nil
	}
	last := 4*version + 10
	if version <= 6 {
		return []int{6, last}
	}
	mid := 22 + 2*(version-7)
	return []int{6, mid, last}
}

func drawAlignmentPattern(grid, isFunc [][]bool, cx, cy int) {
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			ax, ay := dx, dy
			if ax < 0 {
				ax = -ax
			}
			if ay < 0 {
				ay = -ay
			}
			dist := ax
			if ay > dist {
				dist = ay
			}
			setFunctionModule(grid, isFunc, cx+dx, cy+dy, dist != 1)
		}
	}
}

func drawFunctionPatterns(grid, isFunc [][]bool, version, size int) {
	// Timing patterns
	for i := 0; i < size; i++ {
		setFunctionModule(grid, isFunc, 6, i, i%2 == 0)
		setFunctionModule(grid, isFunc, i, 6, i%2 == 0)
	}

	// Finder patterns
	drawFinderPattern(grid, isFunc, 3, 3, size)
	drawFinderPattern(grid, isFunc, size-4, 3, size)
	drawFinderPattern(grid, isFunc, 3, size-4, size)

	// Alignment patterns
	centers := alignmentPatternCenters(version)
	n := len(centers)
	for i, y := range centers {
		for j, x := range centers {
			if (i == 0 && j == 0) || (i == 0 && j == n-1) || (i == n-1 && j == 0) {
				continue
			}
			drawAlignmentPattern(grid, isFunc, x, y)
		}
	}

	// Reserve format information strips + fixed dark module
	setFunctionModule(grid, isFunc, 8, size-8, true)
	for i := 0; i <= 8; i++ {
		if i != 6 {
			isFunc[8][i] = true
			isFunc[i][8] = true
		}
	}
	for i := size - 8; i < size; i++ {
		isFunc[8][i] = true
		if i != size-8 {
			isFunc[i][8] = true
		}
	}

	// Version information for V >= 7
	if version >= 7 {
		rem := version
		for i := 0; i < 12; i++ {
			rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
		}
		bits := (version << 12) | rem
		for i := 0; i < 18; i++ {
			bit := ((bits >> uint(i)) & 1) != 0
			a := size - 11 + i%3
			b := i / 3
			setFunctionModule(grid, isFunc, a, b, bit)
			setFunctionModule(grid, isFunc, b, a, bit)
		}
	}
}

func drawFormatBits(grid, isFunc [][]bool, size, mask int) {
	// ECC Level L indicator = 01 (bits: 01xxx where xxx = mask)
	data := (0b01 << 3) | (mask & 0x7)
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	bits := ((data << 10) | rem) ^ 0x5412

	// Copy 1 around top-left finder
	for i := 0; i <= 5; i++ {
		setFunctionModule(grid, isFunc, 8, i, ((bits>>uint(i))&1) != 0)
	}
	setFunctionModule(grid, isFunc, 8, 7, ((bits>>6)&1) != 0)
	setFunctionModule(grid, isFunc, 8, 8, ((bits>>7)&1) != 0)
	setFunctionModule(grid, isFunc, 7, 8, ((bits>>8)&1) != 0)
	for i := 9; i < 15; i++ {
		setFunctionModule(grid, isFunc, 14-i, 8, ((bits>>uint(i))&1) != 0)
	}

	// Copy 2 around top-right and bottom-left finders
	for i := 0; i < 8; i++ {
		setFunctionModule(grid, isFunc, size-1-i, 8, ((bits>>uint(i))&1) != 0)
	}
	for i := 8; i < 15; i++ {
		setFunctionModule(grid, isFunc, 8, size-15+i, ((bits>>uint(i))&1) != 0)
	}
}

func drawCodewords(grid, isFunc [][]bool, data []byte, size int) {
	bitIdx := 0
	totalBits := len(data) * 8
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				upward := ((right + 1) & 2) == 0
				y := vert
				if upward {
					y = size - 1 - vert
				}
				if !isFunc[y][x] {
					dark := false
					if bitIdx < totalBits {
						dark = ((data[bitIdx>>3] >> uint(7-(bitIdx&7))) & 1) != 0
						bitIdx++
					}
					grid[y][x] = dark
				}
			}
		}
	}
}

func applyMask(grid, isFunc [][]bool, size, mask int) {
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if isFunc[y][x] {
				continue
			}
			var invert bool
			switch mask {
			case 0:
				invert = (x+y)%2 == 0
			case 1:
				invert = y%2 == 0
			case 2:
				invert = x%3 == 0
			case 3:
				invert = (x+y)%3 == 0
			case 4:
				invert = (x/3+y/2)%2 == 0
			case 5:
				invert = (x*y)%2+(x*y)%3 == 0
			case 6:
				invert = ((x*y)%2+(x*y)%3)%2 == 0
			case 7:
				invert = ((x+y)%2+(x*y)%3)%2 == 0
			}
			if invert {
				grid[y][x] = !grid[y][x]
			}
		}
	}
}

func scorePenalty(grid [][]bool, size int) int {
	penalty := 0

	// N1: 5+ consecutive same-color modules in rows and columns
	for y := 0; y < size; y++ {
		runColor := false
		runLen := 0
		for x := 0; x < size; x++ {
			if x == 0 || grid[y][x] != runColor {
				runColor = grid[y][x]
				runLen = 1
			} else {
				runLen++
				if runLen == 5 {
					penalty += 3
				} else if runLen > 5 {
					penalty++
				}
			}
		}
	}
	for x := 0; x < size; x++ {
		runColor := false
		runLen := 0
		for y := 0; y < size; y++ {
			if y == 0 || grid[y][x] != runColor {
				runColor = grid[y][x]
				runLen = 1
			} else {
				runLen++
				if runLen == 5 {
					penalty += 3
				} else if runLen > 5 {
					penalty++
				}
			}
		}
	}

	// N2: 2x2 same-color blocks
	for y := 0; y < size-1; y++ {
		for x := 0; x < size-1; x++ {
			c := grid[y][x]
			if c == grid[y][x+1] && c == grid[y+1][x] && c == grid[y+1][x+1] {
				penalty += 3
			}
		}
	}

	// N3: finder-like 1:1:3:1:1 patterns
	checkLine := func(seq []bool) int {
		hits := 0
		for i := 0; i+10 < len(seq); i++ {
			// Dark-light-dark3-light-dark with 4 light either side
			p1 := i+6 < len(seq) && seq[i] && !seq[i+1] && seq[i+2] && seq[i+3] && seq[i+4] && !seq[i+5] && seq[i+6]
			if !p1 {
				continue
			}
			right4 := i+10 < len(seq) && !seq[i+7] && !seq[i+8] && !seq[i+9] && !seq[i+10]
			left4 := i >= 4 && !seq[i-4] && !seq[i-3] && !seq[i-2] && !seq[i-1]
			if right4 || left4 {
				hits += 40
			}
		}
		return hits
	}
	for y := 0; y < size; y++ {
		penalty += checkLine(grid[y])
	}
	col := make([]bool, size)
	for x := 0; x < size; x++ {
		for y := 0; y < size; y++ {
			col[y] = grid[y][x]
		}
		penalty += checkLine(col)
	}

	// N4: dark module balance deviation from 50%
	dark := 0
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if grid[y][x] {
				dark++
			}
		}
	}
	total := size * size
	k := ((dark*100)/total - 50) / 5
	if k < 0 {
		k = -k
	}
	penalty += k * 10
	return penalty
}
