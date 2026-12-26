package docpreview

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

var ole2Magic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

const (
	cfbEndOfChain = 0xFFFFFFFE
	cfbFreeSect   = 0xFFFFFFFF
	cfbMaxChain   = 100_000
)

type cfbDirEntry struct {
	name       string
	objType    byte
	startSect  uint32
	streamSize uint64
}

type cfbArchive struct {
	data           []byte
	sectorSize     int
	miniSectorSize int
	miniCutoff     uint32
	fat            []uint32
	miniFAT        []uint32
	miniStream     []byte
	dirs           []cfbDirEntry
}

func openCFB(data []byte) (*cfbArchive, error) {
	if len(data) < 512 || !bytes.HasPrefix(data, ole2Magic) {
		return nil, errors.New("invalid OLE2 compound file header")
	}

	sectorShift := binary.LittleEndian.Uint16(data[30:32])
	if sectorShift != 9 && sectorShift != 12 {
		return nil, fmt.Errorf("unsupported OLE2 sector shift %d", sectorShift)
	}
	sectorSize := 1 << sectorShift

	miniShift := binary.LittleEndian.Uint16(data[32:34])
	if miniShift == 0 || miniShift > 12 {
		miniShift = 6
	}
	miniSectorSize := 1 << miniShift

	firstDirSect := binary.LittleEndian.Uint32(data[48:52])
	miniCutoff := binary.LittleEndian.Uint32(data[56:60])
	firstMiniFATSect := binary.LittleEndian.Uint32(data[60:64])
	numMiniFATSects := binary.LittleEndian.Uint32(data[64:68])
	firstDIFATSect := binary.LittleEndian.Uint32(data[68:72])
	numDIFATSects := binary.LittleEndian.Uint32(data[72:76])

	// Collect FAT sector IDs from header DIFAT (109 entries at offset 76..512) + DIFAT chain.
	var fatSects []uint32
	for i := range 109 {
		off := 76 + i*4
		s := binary.LittleEndian.Uint32(data[off : off+4])
		if s == cfbFreeSect || s == cfbEndOfChain {
			continue
		}
		fatSects = append(fatSects, s)
	}

	entriesPerFATSect := sectorSize / 4
	maxFATSects := max((len(data)/sectorSize)/entriesPerFATSect+16, 256)

	seenDIFAT := make(map[uint32]bool)
	curDIFAT := firstDIFATSect
	for i := uint32(0); i < numDIFATSects && curDIFAT != cfbEndOfChain && curDIFAT != cfbFreeSect && len(fatSects) < maxFATSects; i++ {
		if seenDIFAT[curDIFAT] {
			break
		}
		seenDIFAT[curDIFAT] = true
		off := cfbSectorOffset(curDIFAT, sectorSize)
		if off < 0 || off+sectorSize > len(data) {
			break
		}
		entriesPerSect := sectorSize/4 - 1
		for j := range entriesPerSect {
			if len(fatSects) >= maxFATSects {
				break
			}
			s := binary.LittleEndian.Uint32(data[off+j*4 : off+j*4+4])
			if s != cfbFreeSect && s != cfbEndOfChain {
				fatSects = append(fatSects, s)
			}
		}
		curDIFAT = binary.LittleEndian.Uint32(data[off+entriesPerSect*4 : off+sectorSize])
	}

	// Build FAT table.
	fat := make([]uint32, 0, min(len(fatSects), maxFATSects)*entriesPerFATSect)
	for _, fs := range fatSects {
		off := cfbSectorOffset(fs, sectorSize)
		if off < 0 || off+sectorSize > len(data) {
			continue
		}
		for j := range entriesPerFATSect {
			fat = append(fat, binary.LittleEndian.Uint32(data[off+j*4:off+j*4+4]))
		}
	}

	arc := &cfbArchive{
		data:           data,
		sectorSize:     sectorSize,
		miniSectorSize: miniSectorSize,
		miniCutoff:     miniCutoff,
		fat:            fat,
	}

	// Read directory stream.
	dirBytes, err := arc.readRegularStream(firstDirSect, 0)
	if err != nil {
		return nil, fmt.Errorf("read OLE2 directory: %w", err)
	}
	for off := 0; off+128 <= len(dirBytes); off += 128 {
		ent := dirBytes[off : off+128]
		nameLen := int(binary.LittleEndian.Uint16(ent[64:66]))
		objType := ent[66]
		if objType == 0 || nameLen < 2 || nameLen > 64 {
			continue
		}
		nameBytes := ent[0 : nameLen-2] // drop UTF-16LE NUL terminator
		name := decodeUTF16(nameBytes, binary.LittleEndian)
		startSect := binary.LittleEndian.Uint32(ent[116:120])
		sizeLow := uint64(binary.LittleEndian.Uint32(ent[120:124]))
		sizeHigh := uint64(binary.LittleEndian.Uint32(ent[124:128]))
		streamSize := sizeLow
		if sectorSize == 4096 {
			streamSize |= sizeHigh << 32
		}
		arc.dirs = append(arc.dirs, cfbDirEntry{
			name:       name,
			objType:    objType,
			startSect:  startSect,
			streamSize: streamSize,
		})
	}

	// Build MiniFAT + MiniStream from Root Entry (objType == 5) if present.
	if numMiniFATSects > 0 && firstMiniFATSect != cfbEndOfChain && firstMiniFATSect != cfbFreeSect && sectorSize > 0 {
		miniFATBytes := uint64(numMiniFATSects) * uint64(sectorSize)
		if mfBytes, err := arc.readRegularStream(firstMiniFATSect, miniFATBytes); err == nil {
			arc.miniFAT = make([]uint32, len(mfBytes)/4)
			for i := range arc.miniFAT {
				arc.miniFAT[i] = binary.LittleEndian.Uint32(mfBytes[i*4 : i*4+4])
			}
		}
	}
	for _, d := range arc.dirs {
		if d.objType == 5 && d.startSect != cfbEndOfChain && d.startSect != cfbFreeSect && d.streamSize > 0 {
			if ms, err := arc.readRegularStream(d.startSect, d.streamSize); err == nil {
				arc.miniStream = ms
			}
			break
		}
	}

	return arc, nil
}

func cfbSectorOffset(sect uint32, sectorSize int) int {
	// Header always occupies 512 bytes (or sectorSize for v4 4096-byte sectors, where sect 0 is at offset sectorSize).
	headerBytes := max(512, sectorSize)
	off64 := int64(headerBytes) + int64(sect)*int64(sectorSize)
	if off64 < 0 || off64 > int64(MaxInputBytes*2) {
		return -1
	}
	return int(off64)
}

func (a *cfbArchive) readRegularStream(startSect uint32, expectedSize uint64) ([]byte, error) {
	var buf bytes.Buffer
	growCap := min(expectedSize, uint64(len(a.data)), uint64(maxZipEntryUncompressed))
	if growCap > 0 {
		buf.Grow(int(growCap))
	}
	seen := make(map[uint32]bool)
	cur := startSect
	for steps := 0; cur != cfbEndOfChain && cur != cfbFreeSect && steps < cfbMaxChain; steps++ {
		if seen[cur] {
			break
		}
		seen[cur] = true
		off := cfbSectorOffset(cur, a.sectorSize)
		if off < 0 || off+a.sectorSize > len(a.data) {
			break
		}
		buf.Write(a.data[off : off+a.sectorSize])
		if int64(buf.Len()) > maxZipEntryUncompressed {
			return nil, errors.New("OLE2 stream exceeds size cap")
		}
		if int(cur) >= len(a.fat) {
			break
		}
		cur = a.fat[cur]
	}
	out := buf.Bytes()
	if expectedSize > 0 && uint64(len(out)) > expectedSize {
		out = out[:expectedSize]
	}
	return out, nil
}

func (a *cfbArchive) readMiniStream(startSect uint32, expectedSize uint64) ([]byte, error) {
	if len(a.miniStream) == 0 || len(a.miniFAT) == 0 {
		return nil, errors.New("OLE2 mini stream unavailable")
	}
	var buf bytes.Buffer
	seen := make(map[uint32]bool)
	cur := startSect
	for steps := 0; cur != cfbEndOfChain && cur != cfbFreeSect && steps < cfbMaxChain; steps++ {
		if seen[cur] {
			break
		}
		seen[cur] = true
		off := int(cur) * a.miniSectorSize
		if off < 0 || off+a.miniSectorSize > len(a.miniStream) {
			break
		}
		buf.Write(a.miniStream[off : off+a.miniSectorSize])
		if int64(buf.Len()) > maxZipEntryUncompressed {
			return nil, errors.New("OLE2 mini stream exceeds size cap")
		}
		if int(cur) >= len(a.miniFAT) {
			break
		}
		cur = a.miniFAT[cur]
	}
	out := buf.Bytes()
	if expectedSize > 0 && uint64(len(out)) > expectedSize {
		out = out[:expectedSize]
	}
	return out, nil
}

func (a *cfbArchive) openStream(names ...string) ([]byte, bool) {
	for _, want := range names {
		for _, d := range a.dirs {
			if d.objType != 2 {
				continue
			}
			if strings.EqualFold(d.name, want) {
				if d.streamSize == 0 {
					return []byte{}, true
				}
				if d.streamSize < uint64(a.miniCutoff) && len(a.miniStream) > 0 {
					if b, err := a.readMiniStream(d.startSect, d.streamSize); err == nil {
						return b, true
					}
				}
				if b, err := a.readRegularStream(d.startSect, d.streamSize); err == nil {
					return b, true
				}
			}
		}
	}
	return nil, false
}

func sniffOLE2Format(data []byte) string {
	arc, err := openCFB(data)
	if err != nil {
		return ""
	}
	if _, ok := arc.openStream("Workbook", "Book"); ok {
		return fmtXLS
	}
	if _, ok := arc.openStream("WordDocument"); ok {
		return fmtDOC
	}
	return ""
}

// --- Legacy Excel (.xls BIFF8) extraction ---

type biffRecord struct {
	id   uint16
	off  int
	data []byte
}

func extractXLS(data []byte) (Result, error) {
	arc, err := openCFB(data)
	if err != nil {
		return Result{}, fmt.Errorf("invalid xls compound file: %w", err)
	}
	wb, ok := arc.openStream("Workbook", "Book")
	if !ok || len(wb) < 4 {
		return Result{}, errors.New("xls missing Workbook stream")
	}

	records := parseBIFFRecords(wb)
	if len(records) == 0 {
		return Result{}, errors.New("xls workbook contains no BIFF records")
	}

	type boundSheet struct {
		offset int
		name   string
	}
	var boundSheets []boundSheet
	var sst []string

	for i := 0; i < len(records); i++ {
		rec := records[i]
		switch rec.id {
		case 0x0085: // BOUNDSHEET
			if len(rec.data) >= 8 {
				shOff := int(binary.LittleEndian.Uint32(rec.data[0:4]))
				name, _ := readBIFFShortUnicodeString(rec.data[6:])
				if name == "" {
					name = fmt.Sprintf("Sheet %d", len(boundSheets)+1)
				}
				boundSheets = append(boundSheets, boundSheet{offset: shOff, name: name})
			}
		case 0x00FC: // SST + any immediate CONTINUE (0x003C) records
			var chunks [][]byte
			chunks = append(chunks, rec.data)
			for i+1 < len(records) && records[i+1].id == 0x003C {
				i++
				chunks = append(chunks, records[i].data)
			}
			sst = parseBIFFSST(chunks)
		}
	}

	if len(boundSheets) == 0 {
		boundSheets = []boundSheet{{offset: 0, name: "Sheet 1"}}
	}

	anyTruncated := false
	if len(boundSheets) > maxSheets {
		boundSheets = boundSheets[:maxSheets]
		anyTruncated = true
	}

	sheets := make([]SheetPreview, 0, len(boundSheets))
	for _, bs := range boundSheets {
		sh := parseBIFFWorksheet(bs.name, wb, bs.offset, sst)
		if sh.Truncated {
			anyTruncated = true
		}
		sheets = append(sheets, sh)
	}

	return Result{
		Kind:      KindTable,
		Truncated: anyTruncated,
		Sheets:    sheets,
	}, nil
}

func parseBIFFRecords(stream []byte) []biffRecord {
	var out []biffRecord
	pos := 0
	for pos+4 <= len(stream) {
		id := binary.LittleEndian.Uint16(stream[pos : pos+2])
		length := int(binary.LittleEndian.Uint16(stream[pos+2 : pos+4]))
		if pos+4+length > len(stream) {
			break
		}
		out = append(out, biffRecord{
			id:   id,
			off:  pos,
			data: stream[pos+4 : pos+4+length],
		})
		pos += 4 + length
	}
	return out
}

func readBIFFShortUnicodeString(b []byte) (string, int) {
	if len(b) < 2 {
		return "", 0
	}
	charCount := int(b[0])
	flags := b[1]
	isUTF16 := (flags & 0x01) != 0
	pos := 2
	if isUTF16 {
		need := charCount * 2
		if pos+need > len(b) {
			need = ((len(b) - pos) / 2) * 2
		}
		return sanitizeCell(decodeUTF16(b[pos:pos+need], binary.LittleEndian)), pos + need
	}
	if pos+charCount > len(b) {
		charCount = len(b) - pos
	}
	return sanitizeCell(decodeLatin1(b[pos : pos+charCount])), pos + charCount
}

func readBIFFUnicodeString(b []byte) string {
	if len(b) < 3 {
		return ""
	}
	charCount := int(binary.LittleEndian.Uint16(b[0:2]))
	flags := b[2]
	pos := 3
	isUTF16 := (flags & 0x01) != 0
	if (flags & 0x08) != 0 { // rich text runs count
		pos += 2
	}
	if (flags & 0x04) != 0 { // phonetic size
		pos += 4
	}
	if pos >= len(b) {
		return ""
	}
	if isUTF16 {
		need := charCount * 2
		if pos+need > len(b) {
			need = ((len(b) - pos) / 2) * 2
		}
		return sanitizeCell(decodeUTF16(b[pos:pos+need], binary.LittleEndian))
	}
	if pos+charCount > len(b) {
		charCount = len(b) - pos
	}
	return sanitizeCell(decodeLatin1(b[pos : pos+charCount]))
}

func parseBIFFSST(chunks [][]byte) []string {
	if len(chunks) == 0 || len(chunks[0]) < 8 {
		return nil
	}
	uniqueCount := int(binary.LittleEndian.Uint32(chunks[0][4:8]))
	if uniqueCount <= 0 || uniqueCount > 200_000 {
		return nil
	}

	chunkIdx := 0
	pos := 8
	readByte := func() (byte, bool) {
		for chunkIdx < len(chunks) && pos >= len(chunks[chunkIdx]) {
			chunkIdx++
			pos = 0
		}
		if chunkIdx >= len(chunks) {
			return 0, false
		}
		v := chunks[chunkIdx][pos]
		pos++
		return v, true
	}
	readU16 := func() (uint16, bool) {
		b0, ok0 := readByte()
		b1, ok1 := readByte()
		if !ok0 || !ok1 {
			return 0, false
		}
		return uint16(b0) | uint16(b1)<<8, true
	}
	readU32 := func() (uint32, bool) {
		lo, ok0 := readU16()
		hi, ok1 := readU16()
		if !ok0 || !ok1 {
			return 0, false
		}
		return uint32(lo) | uint32(hi)<<16, true
	}

	out := make([]string, 0, min(uniqueCount, 4096))
	for range uniqueCount {
		charCount, ok := readU16()
		if !ok {
			break
		}
		flags, ok := readByte()
		if !ok {
			break
		}
		isUTF16 := (flags & 0x01) != 0
		hasRich := (flags & 0x08) != 0
		hasExt := (flags & 0x04) != 0

		var richRuns uint16
		var extBytes uint32
		if hasRich {
			richRuns, ok = readU16()
			if !ok {
				break
			}
		}
		if hasExt {
			extBytes, ok = readU32()
			if !ok {
				break
			}
		}

		var sb strings.Builder
		remaining := int(charCount)
		for remaining > 0 {
			if chunkIdx >= len(chunks) {
				break
			}
			if pos >= len(chunks[chunkIdx]) {
				chunkIdx++
				pos = 0
				if chunkIdx >= len(chunks) || len(chunks[chunkIdx]) == 0 {
					break
				}
				// Each CONTINUE record begins with a 1-byte compression flag for the continued string.
				contFlag := chunks[chunkIdx][0]
				pos = 1
				isUTF16 = (contFlag & 0x01) != 0
			}
			avail := len(chunks[chunkIdx]) - pos
			if isUTF16 {
				takeChars := min(remaining, avail/2)
				if takeChars <= 0 {
					pos = len(chunks[chunkIdx])
					continue
				}
				sb.WriteString(decodeUTF16(chunks[chunkIdx][pos:pos+takeChars*2], binary.LittleEndian))
				pos += takeChars * 2
				remaining -= takeChars
			} else {
				takeChars := min(remaining, avail)
				sb.WriteString(decodeLatin1(chunks[chunkIdx][pos : pos+takeChars]))
				pos += takeChars
				remaining -= takeChars
			}
		}

		// Skip trailing rich-text formatting runs (4 bytes each) and phonetic extension bytes.
		skip := int64(richRuns)*4 + int64(extBytes)
		for skip > 0 && chunkIdx < len(chunks) {
			avail := int64(len(chunks[chunkIdx]) - pos)
			if avail <= 0 {
				chunkIdx++
				pos = 0
				continue
			}
			step := min(skip, avail)
			pos += int(step)
			skip -= step
		}

		out = append(out, sanitizeCell(sb.String()))
	}
	return out
}

func parseBIFFWorksheet(name string, wb []byte, startOff int, sst []string) SheetPreview {
	if startOff < 0 || startOff >= len(wb) {
		return SheetPreview{Name: name, Rows: [][]string{}}
	}
	records := parseBIFFRecords(wb[startOff:])
	rowMap := make(map[int]map[int]string)
	maxCol := 0
	truncated := false
	inSheet := false

	setCell := func(row, col int, val string) {
		if val == "" {
			return
		}
		if col+1 > maxCol {
			maxCol = col + 1
		}
		if col >= maxSheetCols {
			truncated = true
			return
		}
		if len(rowMap) > maxSheetRows+20 {
			truncated = true
			if _, exists := rowMap[row]; !exists {
				return
			}
		}
		m, ok := rowMap[row]
		if !ok {
			m = make(map[int]string)
			rowMap[row] = m
		}
		m[col] = val
	}

	var lastFormulaRow, lastFormulaCol int
	expectFormulaString := false

	for _, rec := range records {
		switch rec.id {
		case 0x0809: // BOF
			inSheet = true
			expectFormulaString = false
		case 0x000A: // EOF
			if inSheet {
				goto done
			}
		case 0x00FD: // LABELSST
			expectFormulaString = false
			if len(rec.data) >= 10 {
				row := int(binary.LittleEndian.Uint16(rec.data[0:2]))
				col := int(binary.LittleEndian.Uint16(rec.data[2:4]))
				idx := int(binary.LittleEndian.Uint32(rec.data[6:10]))
				if idx >= 0 && idx < len(sst) {
					setCell(row, col, sst[idx])
				}
			}
		case 0x0204: // LABEL
			expectFormulaString = false
			if len(rec.data) >= 9 {
				row := int(binary.LittleEndian.Uint16(rec.data[0:2]))
				col := int(binary.LittleEndian.Uint16(rec.data[2:4]))
				setCell(row, col, readBIFFUnicodeString(rec.data[6:]))
			}
		case 0x0203: // NUMBER
			expectFormulaString = false
			if len(rec.data) >= 14 {
				row := int(binary.LittleEndian.Uint16(rec.data[0:2]))
				col := int(binary.LittleEndian.Uint16(rec.data[2:4]))
				val := math.Float64frombits(binary.LittleEndian.Uint64(rec.data[6:14]))
				setCell(row, col, formatBIFFFloat(val))
			}
		case 0x027E: // RK
			expectFormulaString = false
			if len(rec.data) >= 10 {
				row := int(binary.LittleEndian.Uint16(rec.data[0:2]))
				col := int(binary.LittleEndian.Uint16(rec.data[2:4]))
				rk := binary.LittleEndian.Uint32(rec.data[6:10])
				setCell(row, col, formatBIFFFloat(decodeRKValue(rk)))
			}
		case 0x00BD: // MULRK
			expectFormulaString = false
			if len(rec.data) >= 12 {
				row := int(binary.LittleEndian.Uint16(rec.data[0:2]))
				firstCol := int(binary.LittleEndian.Uint16(rec.data[2:4]))
				lastCol := int(binary.LittleEndian.Uint16(rec.data[len(rec.data)-2:]))
				count := lastCol - firstCol + 1
				for i := 0; i < count && 4+i*6+6 <= len(rec.data)-2; i++ {
					rk := binary.LittleEndian.Uint32(rec.data[4+i*6+2 : 4+i*6+6])
					setCell(row, firstCol+i, formatBIFFFloat(decodeRKValue(rk)))
				}
			}
		case 0x0205: // BOOLERR
			expectFormulaString = false
			if len(rec.data) >= 8 {
				row := int(binary.LittleEndian.Uint16(rec.data[0:2]))
				col := int(binary.LittleEndian.Uint16(rec.data[2:4]))
				if rec.data[7] == 0 { // boolean
					if rec.data[6] != 0 {
						setCell(row, col, "TRUE")
					} else {
						setCell(row, col, "FALSE")
					}
				}
			}
		case 0x0006: // FORMULA
			expectFormulaString = false
			if len(rec.data) >= 14 {
				row := int(binary.LittleEndian.Uint16(rec.data[0:2]))
				col := int(binary.LittleEndian.Uint16(rec.data[2:4]))
				if rec.data[12] == 0xFF && rec.data[13] == 0xFF {
					switch rec.data[6] {
					case 0: // string follows in STRING record
						lastFormulaRow = row
						lastFormulaCol = col
						expectFormulaString = true
					case 1:
						if rec.data[8] != 0 {
							setCell(row, col, "TRUE")
						} else {
							setCell(row, col, "FALSE")
						}
					}
				} else {
					val := math.Float64frombits(binary.LittleEndian.Uint64(rec.data[6:14]))
					setCell(row, col, formatBIFFFloat(val))
				}
			}
		case 0x0207: // STRING (cached result of previous FORMULA)
			if expectFormulaString {
				setCell(lastFormulaRow, lastFormulaCol, readBIFFUnicodeString(rec.data))
				expectFormulaString = false
			}
		default:
			expectFormulaString = false
		}
	}

done:
	rowIndices := make([]int, 0, len(rowMap))
	for r := range rowMap {
		rowIndices = append(rowIndices, r)
	}
	slices.Sort(rowIndices)

	displayCols := min(maxCol, maxSheetCols)
	var headers []string
	var rows [][]string
	for idx, rNum := range rowIndices {
		line := make([]string, displayCols)
		for col, val := range rowMap[rNum] {
			if col < displayCols {
				line[col] = val
			}
		}
		if idx == 0 {
			headers = line
			continue
		}
		if len(rows) < maxSheetRows {
			rows = append(rows, line)
		} else {
			truncated = true
		}
	}
	if rows == nil {
		rows = [][]string{}
	}
	return SheetPreview{
		Name:      name,
		Headers:   headers,
		Rows:      rows,
		TotalRows: max(len(rowIndices)-1, 0),
		TotalCols: maxCol,
		Truncated: truncated,
	}
}

func decodeRKValue(rk uint32) float64 {
	var val float64
	if (rk & 0x02) != 0 {
		// Signed 30-bit two's complement integer in upper 30 bits.
		raw := rk >> 2
		if (raw & (1 << 29)) != 0 {
			mag := (^raw + 1) & 0x3FFFFFFF
			val = -float64(mag)
		} else {
			val = float64(raw)
		}
	} else {
		// Upper 30 bits of IEEE 754 float64.
		bits := uint64(rk&0xFFFFFFFC) << 32
		val = math.Float64frombits(bits)
	}
	if (rk & 0x01) != 0 {
		val /= 100.0
	}
	return val
}

func formatBIFFFloat(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// --- Legacy Word (.doc 97-2003) extraction ---

func extractDOC(data []byte) (Result, error) {
	arc, err := openCFB(data)
	if err != nil {
		return Result{}, fmt.Errorf("invalid doc compound file: %w", err)
	}
	wordDoc, ok := arc.openStream("WordDocument")
	if !ok || len(wordDoc) < 64 {
		return Result{}, errors.New("doc missing WordDocument stream")
	}

	rawText := extractDOCPieceTableText(arc, wordDoc)
	notice := ""
	if strings.TrimSpace(rawText) == "" {
		rawText = extractDOCFallbackText(wordDoc)
		notice = "legacy_doc_best_effort"
	}

	blocks, truncated := splitPlainTextToDocumentBlocks(cleanWordControlChars(rawText))
	if len(blocks) == 0 {
		notice = "legacy_doc_no_text"
	}

	return Result{
		Kind:      KindDocument,
		Truncated: truncated,
		Notice:    notice,
		Pages: []PagePreview{{
			Index:  1,
			Blocks: blocks,
		}},
	}, nil
}

func extractDOCPieceTableText(arc *cfbArchive, wordDoc []byte) string {
	if len(wordDoc) < 0x1AA {
		return ""
	}
	wIdent := binary.LittleEndian.Uint16(wordDoc[0:2])
	if wIdent != 0xA5EC && wIdent != 0xA5DC {
		return ""
	}
	flags := binary.LittleEndian.Uint16(wordDoc[10:12])
	tableName := "0Table"
	if (flags & 0x0200) != 0 {
		tableName = "1Table"
	}
	tableStream, ok := arc.openStream(tableName)
	if !ok {
		return ""
	}

	// FibRgFcLcb97: fcClx at offset 0x01A2, lcbClx at 0x01A6.
	fcClx := int(binary.LittleEndian.Uint32(wordDoc[0x01A2:0x01A6]))
	lcbClx := int(binary.LittleEndian.Uint32(wordDoc[0x01A6:0x01AA]))
	if fcClx < 0 || lcbClx <= 0 || fcClx+lcbClx > len(tableStream) {
		return ""
	}
	clx := tableStream[fcClx : fcClx+lcbClx]

	// Skip optional Prc blocks (type 0x01) until Pcdt (type 0x02).
	pos := 0
	for pos < len(clx) && clx[pos] == 0x01 {
		if pos+3 > len(clx) {
			return ""
		}
		cbGrpprl := int(binary.LittleEndian.Uint16(clx[pos+1 : pos+3]))
		pos += 3 + cbGrpprl
	}
	if pos+5 > len(clx) || clx[pos] != 0x02 {
		return ""
	}
	pcdtLen := int(binary.LittleEndian.Uint32(clx[pos+1 : pos+5]))
	pos += 5
	if pcdtLen < 12 || pos+pcdtLen > len(clx) {
		return ""
	}
	plcPcd := clx[pos : pos+pcdtLen]

	// PlcPcd layout: (n+1) uint32 CPs followed by n 8-byte PCD entries => 4*(n+1) + 8*n = pcdtLen => n = (pcdtLen - 4) / 12.
	n := (pcdtLen - 4) / 12
	if n <= 0 {
		return ""
	}

	var b strings.Builder
	for i := range n {
		cpStart := binary.LittleEndian.Uint32(plcPcd[i*4 : i*4+4])
		cpEnd := binary.LittleEndian.Uint32(plcPcd[(i+1)*4 : (i+1)*4+4])
		if cpEnd <= cpStart {
			continue
		}
		charCount := int(cpEnd - cpStart)
		pcdOff := (n+1)*4 + i*8
		fcCompressed := binary.LittleEndian.Uint32(plcPcd[pcdOff+2 : pcdOff+6])
		isCompressed := (fcCompressed & 0x40000000) != 0
		fc := int(fcCompressed & 0x3FFFFFFF)

		if isCompressed {
			// Compressed CP1252 stored at fc / 2.
			byteOff := fc / 2
			if byteOff < 0 || byteOff >= len(wordDoc) {
				continue
			}
			end := min(byteOff+charCount, len(wordDoc))
			b.WriteString(decodeCP1252(wordDoc[byteOff:end]))
		} else {
			if fc < 0 || fc >= len(wordDoc) {
				continue
			}
			end := min(fc+charCount*2, len(wordDoc))
			end = fc + ((end-fc)/2)*2
			b.WriteString(decodeUTF16(wordDoc[fc:end], binary.LittleEndian))
		}
		if b.Len() > maxTextBytes*2 {
			break
		}
	}
	return b.String()
}

func extractDOCFallbackText(wordDoc []byte) string {
	// Best-effort extraction of readable UTF-16LE runs inside WordDocument stream.
	var runs []string
	var cur []uint16
	totalChars := 0
	for i := 0; i+1 < len(wordDoc); i += 2 {
		u := binary.LittleEndian.Uint16(wordDoc[i : i+2])
		if (u >= 0x20 && u <= 0x7E) || (u >= 0x00A0 && u <= 0x024F) || (u >= 0x1E00 && u <= 0x1EFF) || u == '\r' || u == '\n' || u == '\t' {
			cur = append(cur, u)
		} else {
			if len(cur) >= 6 {
				s := string(utf16.Decode(cur))
				runs = append(runs, s)
				totalChars += len(s)
				if totalChars > maxTextBytes*2 {
					cur = cur[:0]
					break
				}
			}
			cur = cur[:0]
		}
	}
	if len(cur) >= 6 && totalChars <= maxTextBytes*2 {
		runs = append(runs, string(utf16.Decode(cur)))
	}
	return strings.Join(runs, "\n")
}

func cleanWordControlChars(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	inFieldCode := false
	for _, r := range raw {
		switch r {
		case 0x13: // field begin
			inFieldCode = true
		case 0x14: // field separator (display text follows)
			inFieldCode = false
		case 0x15: // field end
			inFieldCode = false
		case '\r', 0x0B, 0x0C:
			if !inFieldCode {
				b.WriteByte('\n')
			}
		case 0x07: // table cell/row delimiter
			if !inFieldCode {
				b.WriteString(" | ")
			}
		default:
			if !inFieldCode && (r == '\n' || r == '\t' || r >= 0x20) {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func splitPlainTextToDocumentBlocks(clean string) ([]DocumentBlock, bool) {
	lines := strings.Split(sanitizePreviewText(clean), "\n")
	var blocks []DocumentBlock
	totalChars := 0
	truncated := false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		t = strings.Trim(t, "| ")
		if t == "" {
			continue
		}
		totalChars += len(t)
		if totalChars > maxTextBytes {
			truncated = true
			break
		}
		blocks = append(blocks, DocumentBlock{
			Type: blockParagraph,
			Text: t,
		})
	}
	return blocks, truncated
}

func decodeLatin1(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

var cp1252Extra = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

func decodeCP1252(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		if c >= 0x80 && c <= 0x9F {
			runes[i] = cp1252Extra[c-0x80]
		} else {
			runes[i] = rune(c)
		}
	}
	return string(runes)
}
