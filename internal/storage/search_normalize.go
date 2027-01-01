package storage

import (
	"encoding/json/v2"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	maxInboxFTSTokens       = 8
	defaultSnippetMaxRunes  = 140
	matchSourceText         = "text"
	matchSourceMediaExtract = "media_extract"
	matchSourceAttachment   = "attachment"
)

// NormalizeSearchText normalizes text for Vietnamese-friendly diacritic-insensitive
// search matching: NFD decomposition, combining mark removal, đ/Đ -> d folding,
// lowercasing, and whitespace collapsing.
// Kept in 1:1 parity with web/src/lib/search-normalize.ts.
func NormalizeSearchText(input string) string {
	if input == "" {
		return ""
	}
	nfd := norm.NFD.String(input)
	var b strings.Builder
	b.Grow(len(nfd))
	for _, r := range nfd {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if r == 'đ' || r == 'Đ' {
			b.WriteByte('d')
			continue
		}
		b.WriteRune(r)
	}
	lowered := strings.ToLower(b.String())
	fields := strings.Fields(lowered)
	if len(fields) == 0 {
		return ""
	}
	return strings.Join(fields, " ")
}

// ExtractAttachmentSearchNames parses attachments_json and returns distinct,
// non-empty file_name and title values joined by spaces. Returns "" on empty or
// malformed JSON.
func ExtractAttachmentSearchNames(attachmentsJSON string) string {
	trimmed := strings.TrimSpace(attachmentsJSON)
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		return ""
	}
	var atts []struct {
		FileName string `json:"file_name"`
		Title    string `json:"title"`
	}
	if err := json.Unmarshal([]byte(trimmed), &atts); err != nil || len(atts) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(atts)*2)
	parts := make([]string, 0, len(atts)*2)
	add := func(raw string) {
		val := strings.TrimSpace(raw)
		if val == "" {
			return
		}
		if _, exists := seen[val]; exists {
			return
		}
		seen[val] = struct{}{}
		parts = append(parts, val)
	}
	for _, att := range atts {
		add(att.FileName)
		add(att.Title)
	}
	return strings.Join(parts, " ")
}

// BuildInboxSearchDocument builds the normalized full-text search document from
// message text, extracted media text, and attachment filenames/titles.
func BuildInboxSearchDocument(contentText, mediaExtract, attachmentsJSON string) string {
	parts := make([]string, 0, 3)
	if t := strings.TrimSpace(contentText); t != "" {
		parts = append(parts, t)
	}
	if m := strings.TrimSpace(mediaExtract); m != "" {
		parts = append(parts, m)
	}
	if a := ExtractAttachmentSearchNames(attachmentsJSON); a != "" {
		parts = append(parts, a)
	}
	if len(parts) == 0 {
		return ""
	}
	return NormalizeSearchText(strings.Join(parts, " "))
}

// BuildInboxFTSQuery normalizes rawQuery and builds an injection-safe FTS5
// AND-prefix query expression (e.g. `"hop"* "dong"*`) capped at 8 tokens.
func BuildInboxFTSQuery(rawQuery string) (ftsExpr, normQuery string, tokens []string) {
	normQuery = NormalizeSearchText(rawQuery)
	if normQuery == "" {
		return "", "", nil
	}
	rawTokens := strings.Fields(normQuery)
	tokens = make([]string, 0, min(len(rawTokens), maxInboxFTSTokens))
	quoted := make([]string, 0, min(len(rawTokens), maxInboxFTSTokens))
	for _, tok := range rawTokens {
		cleaned := sanitizeFTSToken(tok)
		if cleaned == "" {
			continue
		}
		tokens = append(tokens, cleaned)
		quoted = append(quoted, `"`+cleaned+`"*`)
		if len(tokens) >= maxInboxFTSTokens {
			break
		}
	}
	if len(tokens) == 0 {
		return "", normQuery, nil
	}
	return strings.Join(quoted, " "), normQuery, tokens
}

func sanitizeFTSToken(tok string) string {
	if tok == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(tok))
	hasIndexable := false
	for _, r := range tok {
		switch r {
		case '"', '*', '^', '(', ')', ':':
			continue
		default:
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				hasIndexable = true
			}
			b.WriteRune(r)
		}
	}
	if !hasIndexable {
		return ""
	}
	return b.String()
}

// BuildSearchSnippet builds a diacritic-preserving snippet (~maxRunes) centered
// around the first diacritic-insensitive match across text, media_extract, or
// matchedFileName, returning (snippet, matchSource, fileName).
func BuildSearchSnippet(rawText, mediaExtract, matchedFileName, rawQuery string, maxRunes int) (snippet, matchSource, fileName string) {
	if maxRunes <= 0 {
		maxRunes = defaultSnippetMaxRunes
	}

	type candidate struct {
		text   string
		source string
		file   string
	}
	candidates := []candidate{
		{text: rawText, source: matchSourceText},
		{text: mediaExtract, source: matchSourceMediaExtract},
		{text: matchedFileName, source: matchSourceAttachment, file: strings.TrimSpace(matchedFileName)},
	}

	normQuery := NormalizeSearchText(rawQuery)
	tokens := strings.Fields(normQuery)

	if normQuery != "" {
		// Pass 1: exact normalized phrase match in source priority order.
		for _, c := range candidates {
			if strings.TrimSpace(c.text) == "" {
				continue
			}
			if start, end, ok := findNormalizedMatchOffsets(c.text, normQuery); ok {
				return excerptAroundMatch(c.text, start, end, maxRunes), c.source, c.file
			}
		}
		// Pass 2: earliest individual token match in source priority order.
		for _, c := range candidates {
			if strings.TrimSpace(c.text) == "" {
				continue
			}
			if start, end, ok := findEarliestTokenMatchOffsets(c.text, tokens); ok {
				return excerptAroundMatch(c.text, start, end, maxRunes), c.source, c.file
			}
		}
	}

	// Fallback: leading excerpt of the first non-empty source.
	for _, c := range candidates {
		if strings.TrimSpace(c.text) == "" {
			continue
		}
		return excerptAroundMatch(c.text, 0, 0, maxRunes), c.source, c.file
	}
	return "", matchSourceText, ""
}

type normRuneMap struct {
	normStr    string
	origStarts []int
	origEnds   []int
}

func buildNormRuneMap(src string) normRuneMap {
	origRunes := []rune(src)
	normRunes := make([]rune, 0, len(origRunes))
	origStarts := make([]int, 0, len(origRunes))
	origEnds := make([]int, 0, len(origRunes))

	lastWasSpace := true
	for i, r := range origRunes {
		if unicode.IsSpace(r) {
			if !lastWasSpace {
				normRunes = append(normRunes, ' ')
				origStarts = append(origStarts, i)
				origEnds = append(origEnds, i+1)
				lastWasSpace = true
			}
			continue
		}
		if unicode.Is(unicode.Mn, r) {
			// Extend previous rune's original end past trailing combining marks.
			if n := len(origEnds); n > 0 {
				origEnds[n-1] = i + 1
			}
			continue
		}
		nfd := norm.NFD.String(string(r))
		for _, dr := range nfd {
			if unicode.Is(unicode.Mn, dr) {
				continue
			}
			var folded rune
			if dr == 'đ' || dr == 'Đ' {
				folded = 'd'
			} else {
				folded = unicode.ToLower(dr)
			}
			normRunes = append(normRunes, folded)
			origStarts = append(origStarts, i)
			origEnds = append(origEnds, i+1)
			lastWasSpace = false
		}
	}

	for len(normRunes) > 0 && normRunes[len(normRunes)-1] == ' ' {
		normRunes = normRunes[:len(normRunes)-1]
		origStarts = origStarts[:len(origStarts)-1]
		origEnds = origEnds[:len(origEnds)-1]
	}

	return normRuneMap{
		normStr:    string(normRunes),
		origStarts: origStarts,
		origEnds:   origEnds,
	}
}

func findNormalizedMatchOffsets(src, normNeedle string) (origStart, origEnd int, ok bool) {
	if normNeedle == "" {
		return 0, 0, false
	}
	m := buildNormRuneMap(src)
	byteIdx := strings.Index(m.normStr, normNeedle)
	if byteIdx < 0 {
		return 0, 0, false
	}
	return byteRangeToOrigRunes(m, byteIdx, byteIdx+len(normNeedle))
}

func findEarliestTokenMatchOffsets(src string, tokens []string) (origStart, origEnd int, ok bool) {
	if len(tokens) == 0 {
		return 0, 0, false
	}
	m := buildNormRuneMap(src)
	bestIdx := -1
	bestLen := 0
	for _, tok := range tokens {
		if tok == "" {
			continue
		}
		idx := strings.Index(m.normStr, tok)
		if idx >= 0 && (bestIdx < 0 || idx < bestIdx) {
			bestIdx = idx
			bestLen = len(tok)
		}
	}
	if bestIdx < 0 {
		return 0, 0, false
	}
	return byteRangeToOrigRunes(m, bestIdx, bestIdx+bestLen)
}

func byteRangeToOrigRunes(m normRuneMap, byteStart, byteEnd int) (origStart, origEnd int, ok bool) {
	if len(m.origStarts) == 0 || byteStart < 0 || byteEnd <= byteStart || byteEnd > len(m.normStr) {
		return 0, 0, false
	}
	rStart := -1
	rEnd := -1
	runePos := 0
	for bytePos := range m.normStr {
		if bytePos == byteStart {
			rStart = runePos
		}
		if bytePos >= byteEnd {
			rEnd = runePos
			break
		}
		runePos++
	}
	if byteEnd == len(m.normStr) {
		rEnd = runePos
	}
	if rStart < 0 || rEnd <= rStart || rEnd > len(m.origEnds) {
		return 0, 0, false
	}
	return m.origStarts[rStart], m.origEnds[rEnd-1], true
}

func excerptAroundMatch(src string, matchStart, matchEnd, maxRunes int) string {
	origRunes := []rune(src)
	if len(origRunes) <= maxRunes {
		return strings.TrimSpace(src)
	}

	var start, end int
	if matchEnd <= matchStart {
		start = 0
		end = min(len(origRunes), maxRunes)
	} else {
		matchLen := matchEnd - matchStart
		if matchLen >= maxRunes {
			start = matchStart
			end = min(len(origRunes), start+maxRunes)
		} else {
			lead := (maxRunes - matchLen) / 3
			start = max(0, matchStart-lead)
			end = min(len(origRunes), start+maxRunes)
			if end-start < maxRunes {
				start = max(0, end-maxRunes)
			}
		}
	}

	for start > 0 && start < len(origRunes) && unicode.Is(unicode.Mn, origRunes[start]) {
		start++
	}
	for end > start && end < len(origRunes) && unicode.Is(unicode.Mn, origRunes[end]) {
		end++
	}

	excerpt := strings.TrimSpace(string(origRunes[start:end]))
	if start > 0 && !strings.HasPrefix(excerpt, "…") {
		excerpt = "…" + excerpt
	}
	if end < len(origRunes) && !strings.HasSuffix(excerpt, "…") {
		excerpt += "…"
	}
	return excerpt
}
