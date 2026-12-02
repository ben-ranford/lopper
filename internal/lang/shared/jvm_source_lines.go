package shared

import (
	"bytes"
	"path/filepath"
	"strings"
)

// JVMSourceLines exposes logical source lines and keeps the original byte positions for reports.
type JVMSourceLines struct {
	Content  []byte
	filePath string
	physical []byte
}

func NewJVMSourceLines(raw []byte, filePath string) JVMSourceLines {
	source := JVMSourceLines{Content: raw, filePath: filePath}
	if !strings.EqualFold(filepath.Ext(filePath), ".java") || !bytes.ContainsAny(raw, "\r\\") {
		return source
	}
	code, offsets := javaImportLexicalSource(raw)
	positions := importSourceMask{offsets: offsets}
	for i := 0; i < len(code); {
		next := bytes.IndexAny(code[i:], "\r\n")
		if next < 0 {
			break
		}
		i += next
		start := positions.rawIndex(i)
		if hasBytePrefix(code, i, '\r', '\n') {
			i++
		}
		i++
		end := positions.rawIndex(i)
		if raw[end-1] == '\n' && (end-start == 1 || end-start == 2 && raw[start] == '\r') {
			continue
		}
		if len(source.physical) == 0 {
			source.physical = raw
			source.Content = bytes.Clone(raw)
		}
		// Preserve byte offsets by placing one LF at the end of the entire terminator.
		for j := start; j < end-1; j++ {
			source.Content[j] = ' '
		}
		source.Content[end-1] = '\n'
	}
	return source
}

func (s *JVMSourceLines) ParseImports(parse func(string) (ImportRecord, bool)) []ImportRecord {
	masked := MaskJVMImportSource(s.Content, s.filePath)
	records := make([]ImportRecord, 0)
	row, column, start := 1, 1, 0
	for line := range strings.SplitSeq(string(masked), "\n") {
		if record, ok := parse(line); ok {
			record.Location = Location(s.filePath, row, column+FirstContentColumn(line)-1)
			records = append(records, record)
		}
		end := start + len(line) + 1
		if len(s.physical) == 0 {
			row++
		} else if end <= len(s.physical) {
			// One logical terminator can contain at most one physical CR, LF or CRLF.
			last := bytes.LastIndexAny(s.physical[start:end], "\r\n")
			if last < 0 {
				column += end - start
			} else {
				row++
				column = end - start - last
			}
		}
		start = end
	}
	return records
}
