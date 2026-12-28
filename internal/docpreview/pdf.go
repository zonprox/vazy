package docpreview

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

const (
	maxPDFStreamDecompressed = 4 << 20  // 4 MiB per stream (zlib bomb guard)
	maxPDFTotalDecompressed  = 16 << 20 // 16 MiB total decompressed/scanned across a single PDF
	maxPDFDictBytes          = 256 << 10
	maxPDFObjStmEntries      = 100_000
	maxPDFCMapEntries        = 65_536
	maxPDFTotalCMapEntries   = 131_072
	maxPDFPageContentRefs    = 256
	maxPDFOperandStack       = 4096
	maxPDFStringBytes        = 256 << 10
)

var (
	pdfObjHeaderRe    = regexp.MustCompile(`(?m)(\d+)\s+\d+\s+obj\b`)
	pdfRefRe          = regexp.MustCompile(`(\d+)\s+\d+\s+R\b`)
	pdfFontMapEntryRe = regexp.MustCompile(`/([A-Za-z0-9_+.-]+)\s+(\d+)\s+\d+\s+R\b`)
)

type pdfObject struct {
	id     int
	dict   string
	stream []byte
}

type pdfToUnicodeMap struct {
	single    map[uint32]string
	codeBytes int
}

func extractPDF(data []byte) (Result, error) {
	if !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF")) {
		return Result{}, errors.New("invalid pdf header")
	}

	objs := parsePDFObjects(data)
	expandPDFObjectStreams(objs)

	// Build font ToUnicode CMaps for accurate Vietnamese & Unicode extraction.
	fontCMaps := buildPDFFontCMaps(objs)

	// Identify Page objects in document order.
	pageIDs := collectPDFPageOrder(objs)
	if len(pageIDs) == 0 {
		// Fallback: collect all objects with /Type /Page.
		for id, o := range objs {
			if isPDFPageObject(o.dict) {
				pageIDs = append(pageIDs, id)
			}
		}
		slices.Sort(pageIDs)
	}

	truncated := false
	if len(pageIDs) > maxPages {
		pageIDs = pageIDs[:maxPages]
		truncated = true
	}

	var pages []PagePreview
	totalChars := 0
	totalBudget := int64(maxPDFTotalDecompressed)

	for pageIdx, pid := range pageIDs {
		if totalBudget <= 0 {
			truncated = true
			break
		}
		pageObj := objs[pid]
		pageFonts := resolvePDFPageFonts(pageObj, objs, fontCMaps)
		contentIDs := resolvePDFPageContents(pageObj)

		var pageText strings.Builder
		for _, cid := range contentIDs {
			cObj, ok := objs[cid]
			if !ok || len(cObj.stream) == 0 {
				continue
			}
			decoded, err := decodePDFStream(cObj.dict, cObj.stream, &totalBudget)
			if err != nil {
				continue
			}
			remaining := max(maxTextBytes-totalChars-pageText.Len(), 0)
			extracted, streamTrunc := extractTextFromPDFContentStream(decoded, pageFonts, remaining+4096)
			if extracted != "" {
				if pageText.Len() > 0 {
					pageText.WriteByte('\n')
				}
				pageText.WriteString(extracted)
			}
			if streamTrunc {
				truncated = true
				break
			}
		}

		clean := strings.TrimSpace(sanitizePreviewText(pageText.String()))
		if clean == "" {
			continue
		}
		totalChars += len(clean)
		if totalChars > maxTextBytes {
			clean = truncateBytesValidUTF8(clean, max(maxTextBytes-(totalChars-len(clean)), 0))
			truncated = true
		}
		blocks, _ := splitPlainTextToDocumentBlocks(clean)
		pages = append(pages, PagePreview{
			Index:  pageIdx + 1,
			Label:  fmt.Sprintf("Page %d", pageIdx+1),
			Blocks: blocks,
			Text:   clean,
		})
		if truncated {
			break
		}
	}

	// Fallback for minimal/flat PDFs whose text stream isn't linked via standard Page tree.
	if len(pages) == 0 {
		ids := make([]int, 0, len(objs))
		for id := range objs {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		var fallbackText strings.Builder
		for _, id := range ids {
			if totalBudget <= 0 {
				truncated = true
				break
			}
			o := objs[id]
			if isSkippablePDFFallbackStream(o) {
				continue
			}
			decoded, err := decodePDFStream(o.dict, o.stream, &totalBudget)
			if err != nil || !bytes.Contains(decoded, []byte("BT")) {
				continue
			}
			remaining := max(maxTextBytes-fallbackText.Len(), 0)
			if txt, streamTrunc := extractTextFromPDFContentStream(decoded, nil, remaining+4096); txt != "" {
				if fallbackText.Len() > 0 {
					fallbackText.WriteByte('\n')
				}
				fallbackText.WriteString(txt)
				if streamTrunc {
					truncated = true
					break
				}
			}
			if fallbackText.Len() > maxTextBytes {
				truncated = true
				break
			}
		}
		clean := strings.TrimSpace(sanitizePreviewText(fallbackText.String()))
		if len(clean) > maxTextBytes {
			clean = truncateBytesValidUTF8(clean, maxTextBytes)
			truncated = true
		}
		if clean != "" {
			blocks, _ := splitPlainTextToDocumentBlocks(clean)
			pages = append(pages, PagePreview{
				Index:  1,
				Label:  "Page 1",
				Blocks: blocks,
				Text:   clean,
			})
		}
	}

	notice := ""
	if len(pages) == 0 {
		notice = "scanned_pdf_no_text"
	}

	return Result{
		Kind:      KindDocument,
		Truncated: truncated,
		Notice:    notice,
		Pages:     pages,
	}, nil
}

func isSkippablePDFFallbackStream(o *pdfObject) bool {
	if o == nil || len(o.stream) == 0 {
		return true
	}
	d := o.dict
	return strings.Contains(d, "/Subtype /Image") ||
		strings.Contains(d, "/Subtype/Image") ||
		strings.Contains(d, "/Type /ObjStm") ||
		strings.Contains(d, "/Type/ObjStm") ||
		strings.Contains(d, "/Type /XRef") ||
		strings.Contains(d, "/Type/XRef") ||
		strings.Contains(d, "/Subtype /Type1C") ||
		strings.Contains(d, "/Subtype /CIDFontType0C") ||
		strings.Contains(d, "/Subtype /OpenType") ||
		strings.Contains(d, "/Length1")
}

func findPDFStreamKeyword(chunk []byte) int {
	offset := 0
	for offset < len(chunk) {
		rel := bytes.Index(chunk[offset:], []byte("stream"))
		if rel < 0 {
			return -1
		}
		idx := offset + rel
		after := idx + len("stream")
		prevOK := idx == 0 || chunk[idx-1] == ' ' || chunk[idx-1] == '\t' || chunk[idx-1] == '\r' || chunk[idx-1] == '\n' || chunk[idx-1] == '>'
		nextOK := after < len(chunk) && (chunk[after] == '\r' || chunk[after] == '\n')
		if prevOK && nextOK {
			return idx
		}
		offset = after
	}
	return bytes.Index(chunk, []byte("stream"))
}

func parsePDFObjects(data []byte) map[int]*pdfObject {
	objs := make(map[int]*pdfObject)
	matches := pdfObjHeaderRe.FindAllSubmatchIndex(data, -1)
	for idx, m := range matches {
		id, err := strconv.Atoi(string(data[m[2]:m[3]]))
		if err != nil || id <= 0 {
			continue
		}
		bodyStart := m[1]
		bodyEnd := len(data)
		if idx+1 < len(matches) {
			bodyEnd = matches[idx+1][0]
		}
		chunk := data[bodyStart:bodyEnd]
		if endIdx := bytes.Index(chunk, []byte("endobj")); endIdx >= 0 {
			chunk = chunk[:endIdx]
		}

		obj := &pdfObject{id: id}
		if stIdx := findPDFStreamKeyword(chunk); stIdx >= 0 {
			dictRaw := bytes.TrimSpace(chunk[:stIdx])
			if len(dictRaw) > maxPDFDictBytes {
				dictRaw = dictRaw[:maxPDFDictBytes]
			}
			obj.dict = string(dictRaw)
			streamBody := chunk[stIdx+len("stream"):]
			if bytes.HasPrefix(streamBody, []byte("\r\n")) {
				streamBody = streamBody[2:]
			} else if bytes.HasPrefix(streamBody, []byte("\n")) || bytes.HasPrefix(streamBody, []byte("\r")) {
				streamBody = streamBody[1:]
			}
			if endSt := bytes.LastIndex(streamBody, []byte("endstream")); endSt >= 0 {
				streamBody = streamBody[:endSt]
			}
			streamBody = bytes.TrimRight(streamBody, "\r\n")
			obj.stream = streamBody
		} else {
			dictRaw := bytes.TrimSpace(chunk)
			if len(dictRaw) > maxPDFDictBytes {
				dictRaw = dictRaw[:maxPDFDictBytes]
			}
			obj.dict = string(dictRaw)
		}
		objs[id] = obj
	}
	return objs
}

func expandPDFObjectStreams(objs map[int]*pdfObject) {
	// Snapshot ObjStm objects before inserting expanded entries to avoid mutating objs during iteration.
	var objStms []*pdfObject
	for _, o := range objs {
		if strings.Contains(o.dict, "/ObjStm") && len(o.stream) > 0 {
			objStms = append(objStms, o)
		}
	}

	budget := int64(maxPDFTotalDecompressed)
	for _, o := range objStms {
		if budget <= 0 {
			break
		}
		n := extractPDFIntField(o.dict, "/N")
		first := extractPDFIntField(o.dict, "/First")
		if n <= 0 || n > maxPDFObjStmEntries || first <= 0 {
			continue
		}
		decoded, err := decodePDFStream(o.dict, o.stream, &budget)
		if err != nil || first > len(decoded) {
			continue
		}
		headerFields := strings.Fields(string(decoded[:first]))
		if len(headerFields) < n*2 {
			continue
		}
		type entry struct {
			id  int
			off int
		}
		entries := make([]entry, 0, n)
		for i := range n {
			oid, err1 := strconv.Atoi(headerFields[i*2])
			ooff, err2 := strconv.Atoi(headerFields[i*2+1])
			// Bound ooff before adding first to prevent signed integer overflow -> negative slice index panic.
			if err1 == nil && err2 == nil && oid > 0 && ooff >= 0 && ooff <= len(decoded)-first {
				entries = append(entries, entry{id: oid, off: first + ooff})
			}
		}
		for i, e := range entries {
			if e.off < first || e.off >= len(decoded) {
				continue
			}
			end := len(decoded)
			if i+1 < len(entries) && entries[i+1].off > e.off && entries[i+1].off <= len(decoded) {
				end = entries[i+1].off
			}
			if _, exists := objs[e.id]; !exists {
				rawBytes := bytes.TrimSpace(decoded[e.off:end])
				if len(rawBytes) > maxPDFDictBytes {
					rawBytes = rawBytes[:maxPDFDictBytes]
				}
				objs[e.id] = &pdfObject{id: e.id, dict: string(rawBytes)}
			}
		}
	}
}

func extractPDFIntField(dict, key string) int {
	_, rest, ok := strings.Cut(dict, key)
	if !ok {
		return 0
	}
	rest = strings.TrimSpace(rest)
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	v, _ := strconv.Atoi(rest[:end])
	return v
}

func decodePDFStream(dict string, raw []byte, budget *int64) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	capB := int64(maxPDFStreamDecompressed)
	if budget != nil && *budget < capB {
		capB = *budget
	}
	if capB <= 0 {
		return nil, errors.New("pdf decompression budget exhausted")
	}
	if strings.Contains(dict, "/FlateDecode") {
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer func() { _ = zr.Close() }()
		out, err := io.ReadAll(io.LimitReader(zr, capB+1))
		if err != nil {
			return nil, err
		}
		if int64(len(out)) > capB {
			out = out[:capB]
		}
		if budget != nil {
			*budget -= int64(len(out))
		}
		return out, nil
	}
	if strings.Contains(dict, "/ASCIIHexDecode") {
		limited := raw
		if int64(len(limited)) > capB*2 {
			limited = limited[:capB*2]
		}
		clean := strings.Map(func(r rune) rune {
			if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
				return r
			}
			return -1
		}, string(limited))
		if len(clean)%2 == 1 {
			clean += "0"
		}
		out, err := hex.DecodeString(clean)
		if err != nil {
			return nil, err
		}
		if int64(len(out)) > capB {
			out = out[:capB]
		}
		if budget != nil {
			*budget -= int64(len(out))
		}
		return out, nil
	}
	// Unsupported filter (e.g. DCTDecode / JPXDecode / JBIG2Decode image streams) -> skip.
	if strings.Contains(dict, "/Filter") {
		return nil, errors.New("unsupported pdf stream filter")
	}
	out := raw
	if int64(len(out)) > capB {
		out = out[:capB]
	}
	if budget != nil {
		*budget -= int64(len(out))
	}
	return out, nil
}

func isPDFPageObject(dict string) bool {
	if !strings.Contains(dict, "/Type") {
		return false
	}
	// Match "/Type /Page" but NOT "/Type /Pages".
	idx := strings.Index(dict, "/Page")
	for idx >= 0 {
		after := idx + len("/Page")
		if after >= len(dict) || (dict[after] != 's' && dict[after] != 'S' && (dict[after] < 'a' || dict[after] > 'z') && (dict[after] < 'A' || dict[after] > 'Z')) {
			if strings.Contains(dict[:idx], "/Type") {
				return true
			}
		}
		next := strings.Index(dict[after:], "/Page")
		if next < 0 {
			break
		}
		idx = after + next
	}
	return false
}

func collectPDFPageOrder(objs map[int]*pdfObject) []int {
	// Find root /Pages object (one with /Type /Pages and no /Parent, or first /Type /Pages).
	rootPagesID := 0
	for id, o := range objs {
		if strings.Contains(o.dict, "/Pages") && strings.Contains(o.dict, "/Kids") {
			if !strings.Contains(o.dict, "/Parent") {
				rootPagesID = id
				break
			}
			if rootPagesID == 0 {
				rootPagesID = id
			}
		}
	}
	if rootPagesID == 0 {
		return nil
	}

	var out []int
	visited := make(map[int]bool)
	var walk func(id int)
	walk = func(id int) {
		if visited[id] || len(out) >= maxPages {
			return
		}
		visited[id] = true
		o, ok := objs[id]
		if !ok {
			return
		}
		if strings.Contains(o.dict, "/Kids") {
			kidsSlice := extractPDFArrayAfterKey(o.dict, "/Kids")
			for _, m := range pdfRefRe.FindAllStringSubmatch(kidsSlice, -1) {
				if kidID, err := strconv.Atoi(m[1]); err == nil {
					walk(kidID)
				}
			}
			return
		}
		if isPDFPageObject(o.dict) {
			out = append(out, id)
		}
	}
	walk(rootPagesID)
	return out
}

func extractPDFArrayAfterKey(dict, key string) string {
	_, rest, ok := strings.Cut(dict, key)
	if !ok {
		return ""
	}
	open := strings.IndexByte(rest, '[')
	if open < 0 {
		return ""
	}
	depth := 0
	for i := open; i < len(rest); i++ {
		switch rest[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return rest[open : i+1]
			}
		}
	}
	return rest[open:]
}

func resolvePDFPageContents(page *pdfObject) []int {
	if page == nil {
		return nil
	}
	idx := strings.Index(page.dict, "/Contents")
	if idx < 0 {
		return nil
	}
	rest := strings.TrimSpace(page.dict[idx+len("/Contents"):])
	if strings.HasPrefix(rest, "[") {
		arr := extractPDFArrayAfterKey(page.dict, "/Contents")
		var ids []int
		seen := make(map[int]struct{})
		for _, m := range pdfRefRe.FindAllStringSubmatch(arr, -1) {
			if len(ids) >= maxPDFPageContentRefs {
				break
			}
			if id, err := strconv.Atoi(m[1]); err == nil {
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				ids = append(ids, id)
			}
		}
		return ids
	}
	if m := pdfRefRe.FindStringSubmatch(rest); len(m) >= 2 {
		if id, err := strconv.Atoi(m[1]); err == nil {
			return []int{id}
		}
	}
	return nil
}

func buildPDFFontCMaps(objs map[int]*pdfObject) map[int]*pdfToUnicodeMap {
	out := make(map[int]*pdfToUnicodeMap)
	// Deduplicate shared CMap stream objects and bound total CMap entries across the whole PDF
	// so many font objects referencing one compact CMap cannot multiply heap usage.
	parsedByCMapID := make(map[int]*pdfToUnicodeMap)
	totalEntries := 0
	budget := int64(maxPDFTotalDecompressed)
	for fontID, o := range objs {
		idx := strings.Index(o.dict, "/ToUnicode")
		if idx < 0 {
			continue
		}
		m := pdfRefRe.FindStringSubmatch(o.dict[idx+len("/ToUnicode"):])
		if len(m) < 2 {
			continue
		}
		cmapObjID, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		if cached, ok := parsedByCMapID[cmapObjID]; ok {
			if cached != nil {
				out[fontID] = cached
			}
			continue
		}
		if budget <= 0 || totalEntries >= maxPDFTotalCMapEntries {
			break
		}
		cmapObj, ok := objs[cmapObjID]
		if !ok || len(cmapObj.stream) == 0 {
			parsedByCMapID[cmapObjID] = nil
			continue
		}
		decoded, err := decodePDFStream(cmapObj.dict, cmapObj.stream, &budget)
		if err != nil {
			parsedByCMapID[cmapObjID] = nil
			continue
		}
		remaining := maxPDFTotalCMapEntries - totalEntries
		parsed := parseToUnicodeCMap(string(decoded), min(maxPDFCMapEntries, remaining))
		parsedByCMapID[cmapObjID] = parsed
		if parsed != nil {
			totalEntries += len(parsed.single)
			out[fontID] = parsed
		}
	}
	return out
}

func resolvePDFPageFonts(page *pdfObject, objs map[int]*pdfObject, fontCMaps map[int]*pdfToUnicodeMap) map[string]*pdfToUnicodeMap {
	res := make(map[string]*pdfToUnicodeMap)
	if page == nil || len(fontCMaps) == 0 {
		return res
	}
	resDict := page.dict
	if idx := strings.Index(page.dict, "/Resources"); idx >= 0 {
		after := strings.TrimSpace(page.dict[idx+len("/Resources"):])
		if !strings.HasPrefix(after, "<<") {
			if m := pdfRefRe.FindStringSubmatch(after); len(m) >= 2 {
				if rid, err := strconv.Atoi(m[1]); err == nil && objs[rid] != nil {
					resDict = objs[rid].dict
				}
			}
		}
	}
	fontDict := resDict
	if idx := strings.Index(resDict, "/Font"); idx >= 0 {
		after := strings.TrimSpace(resDict[idx+len("/Font"):])
		if !strings.HasPrefix(after, "<<") {
			if m := pdfRefRe.FindStringSubmatch(after); len(m) >= 2 {
				if fid, err := strconv.Atoi(m[1]); err == nil && objs[fid] != nil {
					fontDict = objs[fid].dict
				}
			}
		} else {
			fontDict = after
		}
	}
	for _, m := range pdfFontMapEntryRe.FindAllStringSubmatch(fontDict, -1) {
		fontName := m[1]
		if fid, err := strconv.Atoi(m[2]); err == nil {
			if cm, ok := fontCMaps[fid]; ok {
				res[fontName] = cm
			}
		}
	}
	return res
}

func parseToUnicodeCMap(raw string, maxEntries int) *pdfToUnicodeMap {
	if maxEntries <= 0 {
		return nil
	}
	cm := &pdfToUnicodeMap{
		single:    make(map[uint32]string),
		codeBytes: 1,
	}

	// Parse beginbfchar ... endbfchar
	pos := 0
	for len(cm.single) < maxEntries {
		start := strings.Index(raw[pos:], "beginbfchar")
		if start < 0 {
			break
		}
		start += pos + len("beginbfchar")
		end := strings.Index(raw[start:], "endbfchar")
		if end < 0 {
			break
		}
		section := raw[start : start+end]
		hexTokens := extractHexTokens(section)
		for i := 0; i+1 < len(hexTokens) && len(cm.single) < maxEntries; i += 2 {
			srcHex := hexTokens[i]
			dstHex := hexTokens[i+1]
			if len(srcHex)/2 > cm.codeBytes && len(srcHex) <= 4 {
				cm.codeBytes = len(srcHex) / 2
			}
			if code, err := strconv.ParseUint(srcHex, 16, 32); err == nil {
				if decoded := decodePDFHexUTF16BE(dstHex); decoded != "" {
					cm.single[uint32(code)] = decoded
				}
			}
		}
		pos = start + end + len("endbfchar")
	}

	// Parse beginbfrange ... endbfrange
	pos = 0
	for len(cm.single) < maxEntries {
		start := strings.Index(raw[pos:], "beginbfrange")
		if start < 0 {
			break
		}
		start += pos + len("beginbfrange")
		end := strings.Index(raw[start:], "endbfrange")
		if end < 0 {
			break
		}
		section := raw[start : start+end]
		for line := range strings.SplitSeq(section, "\n") {
			if len(cm.single) >= maxEntries {
				break
			}
			toks := extractHexTokens(line)
			if len(toks) < 3 {
				continue
			}
			lo, err1 := strconv.ParseUint(toks[0], 16, 32)
			hi, err2 := strconv.ParseUint(toks[1], 16, 32)
			if err1 != nil || err2 != nil || hi < lo || hi-lo > 1024 || hi > math.MaxUint32 {
				continue
			}
			if len(toks[0])/2 > cm.codeBytes && len(toks[0]) <= 4 {
				cm.codeBytes = len(toks[0]) / 2
			}
			if strings.Contains(line, "[") {
				for idx, dstHex := range toks[2:] {
					if len(cm.single) >= maxEntries {
						break
					}
					code := lo + uint64(idx)
					if code > hi || code > math.MaxUint32 {
						break
					}
					if decoded := decodePDFHexUTF16BE(dstHex); decoded != "" {
						cm.single[uint32(code)] = decoded
					}
				}
			} else {
				baseVal, err := strconv.ParseUint(toks[2], 16, 32)
				if err != nil {
					continue
				}
				for code := lo; code <= hi && code <= math.MaxUint32 && len(cm.single) < maxEntries; code++ {
					cp := baseVal + (code - lo)
					if cp > unicode.MaxRune {
						break
					}
					cm.single[uint32(code)] = string(rune(cp))
				}
			}
		}
		pos = start + end + len("endbfrange")
	}

	if len(cm.single) == 0 {
		return nil
	}
	return cm
}

func extractHexTokens(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		if s[i] == '<' {
			end := strings.IndexByte(s[i+1:], '>')
			if end < 0 {
				break
			}
			tok := strings.Map(func(r rune) rune {
				if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
					return r
				}
				return -1
			}, s[i+1:i+1+end])
			if tok != "" {
				out = append(out, tok)
			}
			i = i + 1 + end + 1
			continue
		}
		i++
	}
	return out
}

func decodePDFHexUTF16BE(hexStr string) string {
	if len(hexStr)%2 == 1 {
		hexStr += "0"
	}
	b, err := hex.DecodeString(hexStr)
	if err != nil || len(b) == 0 {
		return ""
	}
	if len(b) == 1 {
		return string(rune(b[0]))
	}
	u16 := make([]uint16, len(b)/2)
	for i := range u16 {
		u16[i] = uint16(b[i*2])<<8 | uint16(b[i*2+1])
	}
	return string(utf16.Decode(u16))
}

func (cm *pdfToUnicodeMap) decodeBytes(raw []byte) string {
	if cm == nil || len(cm.single) == 0 {
		return decodePDFRawString(raw)
	}
	var b strings.Builder
	step := max(cm.codeBytes, 1)
	for i := 0; i < len(raw); {
		if step == 2 && i+1 < len(raw) {
			code := uint32(raw[i])<<8 | uint32(raw[i+1])
			if s, ok := cm.single[code]; ok {
				b.WriteString(s)
				i += 2
				continue
			}
		}
		if s, ok := cm.single[uint32(raw[i])]; ok {
			b.WriteString(s)
			i++
			continue
		}
		if raw[i] >= 0x20 && raw[i] <= 0x7E {
			b.WriteByte(raw[i])
		}
		i++
	}
	return b.String()
}

func decodePDFRawString(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		u16 := make([]uint16, (len(raw)-2)/2)
		for i := range u16 {
			u16[i] = uint16(raw[2+i*2])<<8 | uint16(raw[2+i*2+1])
		}
		return string(utf16.Decode(u16))
	}
	return decodeCP1252(raw)
}

type pdfTokenKind int

const (
	pdfTokOp pdfTokenKind = iota
	pdfTokName
	pdfTokNumber
	pdfTokString
	pdfTokHex
	pdfTokArrayStart
	pdfTokArrayEnd
)

type pdfToken struct {
	kind  pdfTokenKind
	text  string
	bytes []byte
	num   float64
}

type pdfStreamScanner struct {
	data []byte
	i    int
}

func (sc *pdfStreamScanner) nextToken() (pdfToken, bool) {
	data := sc.data
	n := len(data)
	for sc.i < n {
		c := data[sc.i]
		// Skip whitespace.
		if isPDFWhitespace(c) {
			sc.i++
			continue
		}
		// Skip % comments.
		if c == '%' {
			for sc.i < n && data[sc.i] != '\n' && data[sc.i] != '\r' {
				sc.i++
			}
			continue
		}
		// Literal string (...)
		if c == '(' {
			strBytes, next := readPDFLiteralString(data, sc.i, maxPDFStringBytes)
			if next <= sc.i {
				sc.i++
				continue
			}
			sc.i = next
			return pdfToken{kind: pdfTokString, bytes: strBytes}, true
		}
		// Hex string <...> (skip dict << ... >>)
		if c == '<' {
			if sc.i+1 < n && data[sc.i+1] == '<' {
				sc.i += 2
				continue
			}
			end := bytes.IndexByte(data[sc.i+1:], '>')
			if end < 0 {
				sc.i = n
				return pdfToken{}, false
			}
			rawSlice := data[sc.i+1 : sc.i+1+end]
			sc.i = sc.i + 1 + end + 1
			if len(rawSlice) > maxPDFStringBytes*2 {
				rawSlice = rawSlice[:maxPDFStringBytes*2]
			}
			hexRaw := strings.Map(func(r rune) rune {
				if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
					return r
				}
				return -1
			}, string(rawSlice))
			if len(hexRaw)%2 == 1 {
				hexRaw += "0"
			}
			if decoded, err := hex.DecodeString(hexRaw); err == nil {
				return pdfToken{kind: pdfTokHex, bytes: decoded}, true
			}
			continue
		}
		// Skip closing dictionary delimiter >> or any stray closing/brace delimiters.
		if c == '>' {
			if sc.i+1 < n && data[sc.i+1] == '>' {
				sc.i += 2
			} else {
				sc.i++
			}
			continue
		}
		if c == ')' || c == '{' || c == '}' {
			sc.i++
			continue
		}
		if c == '[' {
			sc.i++
			return pdfToken{kind: pdfTokArrayStart}, true
		}
		if c == ']' {
			sc.i++
			return pdfToken{kind: pdfTokArrayEnd}, true
		}
		// Name /Foo
		if c == '/' {
			start := sc.i + 1
			sc.i++
			for sc.i < n && !isPDFDelimiter(data[sc.i]) {
				sc.i++
			}
			return pdfToken{kind: pdfTokName, text: string(data[start:sc.i])}, true
		}
		// Number or operator
		start := sc.i
		for sc.i < n && !isPDFDelimiter(data[sc.i]) {
			sc.i++
		}
		if sc.i == start {
			// Monotonic progress guard: never spin on any unexpected delimiter byte.
			sc.i++
			continue
		}
		word := string(data[start:sc.i])
		if num, err := strconv.ParseFloat(word, 64); err == nil {
			return pdfToken{kind: pdfTokNumber, num: num, text: word}, true
		}
		return pdfToken{kind: pdfTokOp, text: word}, true
	}
	return pdfToken{}, false
}

// skipInlineImageData advances past binary PDF inline image bytes following an ID operator
// up to the terminating EI operator so arbitrary binary bytes do not confuse tokenization.
func (sc *pdfStreamScanner) skipInlineImageData() {
	data := sc.data
	n := len(data)
	pos := sc.i
	if pos < n && isPDFWhitespace(data[pos]) {
		pos++
	}
	for pos+2 <= n {
		rel := bytes.Index(data[pos:], []byte("EI"))
		if rel < 0 {
			return
		}
		idx := pos + rel
		prevOK := idx == 0 || isPDFWhitespace(data[idx-1])
		after := idx + 2
		nextOK := after >= n || isPDFDelimiter(data[after])
		if prevOK && nextOK {
			sc.i = after
			return
		}
		pos = after
	}
}

func extractTextFromPDFContentStream(stream []byte, fonts map[string]*pdfToUnicodeMap, maxOutBytes int) (string, bool) {
	if maxOutBytes <= 0 {
		maxOutBytes = maxTextBytes
	}
	sc := &pdfStreamScanner{data: stream}
	var out strings.Builder
	stack := make([]pdfToken, 0, 16)
	var curFont *pdfToUnicodeMap
	inText := false
	inInlineImage := false
	truncated := false

	appendText := func(s string) {
		if s == "" {
			return
		}
		out.WriteString(s)
	}
	appendLineBreak := func() {
		if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
			out.WriteByte('\n')
		}
	}

	for {
		tok, ok := sc.nextToken()
		if !ok {
			break
		}
		if tok.kind != pdfTokOp {
			if len(stack) < maxPDFOperandStack {
				stack = append(stack, tok)
			}
			continue
		}
		switch tok.text {
		case "BI":
			if !inText {
				inInlineImage = true
			}
		case "ID":
			if !inText && inInlineImage {
				sc.skipInlineImageData()
				inInlineImage = false
			}
		case "EI":
			inInlineImage = false
		case "BT":
			inText = true
			if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
		case "ET":
			inText = false
			appendLineBreak()
		case "Tf":
			if len(stack) >= 2 {
				for _, item := range slices.Backward(stack) {
					if item.kind == pdfTokName {
						curFont = fonts[item.text]
						break
					}
				}
			}
		case "Td", "TD", "T*":
			if inText {
				if tok.text == "T*" {
					appendLineBreak()
				} else if len(stack) >= 2 {
					dy := stack[len(stack)-1].num
					if dy < -1 || dy > 1 {
						appendLineBreak()
					} else if out.Len() > 0 && !strings.HasSuffix(out.String(), " ") && !strings.HasSuffix(out.String(), "\n") {
						out.WriteByte(' ')
					}
				}
			}
		case "Tm":
			if inText && out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
		case "Tj", "'", "\"":
			if inText {
				if tok.text == "'" || tok.text == "\"" {
					appendLineBreak()
				}
				for _, item := range slices.Backward(stack) {
					if item.kind == pdfTokString || item.kind == pdfTokHex {
						appendText(curFont.decodeBytes(item.bytes))
						break
					}
				}
			}
		case "TJ":
			if inText {
				// Find matching array on stack.
				startIdx := -1
				for j, item := range slices.Backward(stack) {
					if item.kind == pdfTokArrayStart {
						startIdx = j
						break
					}
				}
				if startIdx >= 0 {
					for j := startIdx + 1; j < len(stack); j++ {
						el := stack[j]
						switch el.kind {
						case pdfTokString, pdfTokHex:
							appendText(curFont.decodeBytes(el.bytes))
						case pdfTokNumber:
							// Negative kerning adjustment larger than ~150 units indicates a word space.
							if el.num <= -150 {
								appendText(" ")
							}
						case pdfTokOp, pdfTokName, pdfTokArrayStart, pdfTokArrayEnd:
						}
					}
				}
			}
		}
		stack = stack[:0]
		if out.Len() >= maxOutBytes {
			truncated = true
			break
		}
	}

	return strings.TrimSpace(out.String()), truncated
}

func readPDFLiteralString(data []byte, start, maxBytes int) ([]byte, int) {
	var out []byte
	depth := 1
	i := start + 1
	n := len(data)
	for i < n && depth > 0 {
		c := data[i]
		if c == '\\' && i+1 < n {
			i++
			esc := data[i]
			var emitted byte
			hasByte := true
			switch esc {
			case 'n':
				emitted = '\n'
			case 'r':
				emitted = '\r'
			case 't':
				emitted = '\t'
			case 'b':
				emitted = '\b'
			case 'f':
				emitted = '\f'
			case '(', ')', '\\':
				emitted = esc
			case '\r':
				if i+1 < n && data[i+1] == '\n' {
					i++
				}
				hasByte = false
			case '\n':
				// line continuation
				hasByte = false
			default:
				if esc >= '0' && esc <= '7' {
					val := int(esc - '0')
					for k := 0; k < 2 && i+1 < n && data[i+1] >= '0' && data[i+1] <= '7'; k++ {
						i++
						val = val*8 + int(data[i]-'0')
					}
					emitted = byte(val & 0xFF)
				} else {
					emitted = esc
				}
			}
			if hasByte && len(out) < maxBytes {
				out = append(out, emitted)
			}
			i++
			continue
		}
		switch c {
		case '(':
			depth++
			if len(out) < maxBytes {
				out = append(out, c)
			}
		case ')':
			depth--
			if depth > 0 && len(out) < maxBytes {
				out = append(out, c)
			}
		default:
			if len(out) < maxBytes {
				out = append(out, c)
			}
		}
		i++
	}
	return out, i
}

func isPDFWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0
}

func isPDFDelimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\f', 0, '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	default:
		return false
	}
}
