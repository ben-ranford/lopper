package shared

import (
	"bytes"
	"strings"
)

// JVMSourceLines exposes logical source lines and keeps the original byte positions for reports.
type JVMSourceLines struct {
	raw         []byte
	filePath    string
	javaSource  bool
	javaCode    []byte
	javaOffsets []javaImportOffset
}

func NewJVMSourceLines(raw []byte, filePath string) JVMSourceLines {
	source := JVMSourceLines{raw: raw, filePath: filePath, javaSource: isJavaImportSource(filePath)}
	if !source.javaSource {
		return source
	}

	code, offsets := translateJavaImportSource(raw, true)
	if len(offsets) == 0 {
		code = bytes.Clone(code)
	}
	mask := importSourceMask{raw: code, code: code}
	scanImportCode(&mask, true, true, true)
	normalizeJavaImportLineEndings(code)
	source.javaCode, source.javaOffsets = code, offsets
	return source
}

func normalizeJavaImportLineEndings(code []byte) {
	for i, value := range code {
		if value != '\r' {
			continue
		}
		if hasBytePrefix(code, i, '\r', '\n') {
			code[i] = ' '
		} else {
			code[i] = '\n'
		}
	}
}

func (s *JVMSourceLines) Package(parse func([]byte) string) string {
	if s.javaSource {
		return parse(s.javaCode)
	}
	return parse(s.raw)
}

func (s *JVMSourceLines) ParseImports(parse func(string) (ImportRecord, bool)) []ImportRecord {
	if s.javaSource {
		return s.parseJavaImports(parse)
	}

	masked := MaskJVMImportSource(s.raw, s.filePath)
	records := make([]ImportRecord, 0)
	row := 1
	for line := range strings.SplitSeq(string(masked), "\n") {
		if record, ok := parse(line); ok {
			record.Location = LocationFromLine(s.filePath, row-1, line)
			records = append(records, record)
		}
		row++
	}
	return records
}

func (s *JVMSourceLines) parseJavaImports(parse func(string) (ImportRecord, bool)) []ImportRecord {
	records := make([]ImportRecord, 0)
	positions := importSourceMask{offsets: s.javaOffsets}
	physical := javaImportPosition{line: 1, column: 1}
	start := 0
	for line := range strings.SplitSeq(string(s.javaCode), "\n") {
		if record, ok := parse(line); ok {
			indent := len(line) - len(strings.TrimLeft(line, " \t\f"))
			offset := positions.rawIndex(start + indent)
			physical.advance(s.raw, offset)
			record.Location = Location(s.filePath, physical.line, physical.column)
			records = append(records, record)
		}
		start += len(line) + 1
	}
	return records
}

type javaImportPosition struct {
	offset, line, column int
}

func (p *javaImportPosition) advance(raw []byte, next int) {
	for p.offset < next {
		switch raw[p.offset] {
		case '\r':
			if hasBytePrefix(raw, p.offset, '\r', '\n') {
				p.offset++
			}
			fallthrough
		case '\n':
			p.line++
			p.column = 1
		default:
			p.column++
		}
		p.offset++
	}
}

func (s *JVMSourceLines) CountUsage(imports []ImportRecord, countKotlin func([]byte, []ImportRecord) map[string]int) map[string]int {
	if !s.javaSource {
		return countKotlin(s.raw, imports)
	}

	scannable := bytes.Clone(s.javaCode)
	for line := range bytes.SplitSeq(scannable, []byte{'\n'}) {
		for isJavaDirectiveLine(line) {
			end := bytes.IndexByte(line, ';') + 1
			if end == 0 {
				end = len(line)
			}
			for i := range line[:end] {
				line[i] = ' '
			}
			line = line[end:]
		}
	}
	return countImportUsage(scannable, imports, false)
}

func isJavaDirectiveLine(line []byte) bool {
	for first := range bytes.FieldsSeq(line) {
		return string(first) == "package" || string(first) == "import"
	}
	return false
}
