package shared

import (
	"bytes"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

type javaImportOffset struct {
	codeIndex    int
	displacement int
}

func javaImportLexicalSource(raw []byte) ([]byte, []javaImportOffset) {
	return translateJavaImportSource(raw, false)
}

// Java translates eligible Unicode escapes before recognizing comments or literals.
func translateJavaImportSource(raw []byte, decodeNonASCII bool) ([]byte, []javaImportOffset) {
	if !bytes.Contains(raw, []byte(`\u`)) {
		return raw, nil
	}

	var code []byte
	var offsets []javaImportOffset
	start := 0
	previousEscape, oddBackslashes := false, false
	for index := 0; index < len(raw); {
		value, end := javaImportCodeUnit(raw, index, previousEscape || !oddBackslashes)
		previousEscape = end > index+1
		if previousEscape {
			if len(code) == 0 {
				code = make([]byte, 0, len(raw))
			}
			code = append(code, raw[start:index]...)
			code, end = appendJavaImportEscape(code, raw, value, end, decodeNonASCII)
			start = end
			offsets = append(offsets, javaImportOffset{codeIndex: len(code), displacement: end - len(code)})
		}
		oddBackslashes = value == '\\' && !oddBackslashes
		index = end
	}
	if len(offsets) == 0 {
		return raw, nil
	}
	return append(code, raw[start:]...), offsets
}

func appendJavaImportEscape(code, raw []byte, value rune, end int, decodeNonASCII bool) ([]byte, int) {
	if !decodeNonASCII {
		// The position-preserving mask only needs ASCII delimiters.
		if value > 127 {
			value = 0
		}
		return append(code, byte(value)), end
	}
	if utf16.IsSurrogate(value) && end < len(raw) {
		low, next := javaImportCodeUnit(raw, end, true)
		if combined := utf16.DecodeRune(value, low); combined != utf8.RuneError {
			value, end = combined, next
		}
	}
	return utf8.AppendRune(code, value), end
}

func javaImportCodeUnit(content []byte, index int, eligible bool) (rune, int) {
	if !eligible || !hasBytePrefix(content, index, '\\', 'u') {
		return rune(content[index]), index + 1
	}

	digits := index + 2
	for digits < len(content) && content[digits] == 'u' {
		digits++
	}
	if len(content)-digits < 4 {
		return rune(content[index]), index + 1
	}
	end := digits + 4
	value, err := strconv.ParseUint(string(content[digits:end]), 16, 16)
	if err != nil {
		return rune(content[index]), index + 1
	}
	return rune(value), end
}
