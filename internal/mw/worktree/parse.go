package worktree

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Markers in git's raw, numstat and unified diff output.
const (
	rawMarker     = ":"
	binaryCount   = "-"
	hunkMarker    = "@@ "
	binaryMarker  = "Binary files "
	noNewline     = `\`
	statusAdded   = 'A'
	statusDeleted = 'D'
	statusRenamed = 'R'
	statusCopied  = 'C'
	// numstatFields are added, deleted and path.
	numstatFields = 3
)

// parseStat reads `git diff --raw --numstat -z`: raw records name each
// file and its change, numstat records count its lines.
func parseStat(out string) []domain.FileStat {
	tok := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	var files []domain.FileStat
	index := map[string]int{}
	for i := 0; i < len(tok); i++ {
		t := tok[i]
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, rawMarker) {
			fields := strings.Fields(t)
			status := fields[len(fields)-1]
			f := domain.FileStat{Change: change(status[0])}
			if (status[0] == statusRenamed || status[0] == statusCopied) && i+2 < len(tok) {
				f.OldPath, f.Path = tok[i+1], tok[i+2]
				i += 2
			} else if i+1 < len(tok) {
				f.Path = tok[i+1]
				i++
			}
			index[f.Path] = len(files)
			files = append(files, f)
			continue
		}
		parts := strings.SplitN(t, "\t", numstatFields)
		if len(parts) != numstatFields {
			continue
		}
		path := parts[2]
		if path == "" && i+2 < len(tok) {
			path = tok[i+2]
			i += 2
		}
		at, ok := index[path]
		if !ok {
			continue
		}
		if parts[0] == binaryCount {
			files[at].Binary = true
			continue
		}
		files[at].Added, _ = strconv.Atoi(parts[0])
		files[at].Deleted, _ = strconv.Atoi(parts[1])
	}
	return files
}

func change(status byte) domain.FileChange {
	switch status {
	case statusAdded:
		return domain.FileAdded
	case statusDeleted:
		return domain.FileDeleted
	case statusRenamed:
		return domain.FileRenamed
	default:
		return domain.FileModified
	}
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)$`)

// parseHunks reads a unified diff into hunks with line numbers. binary
// reports git's "Binary files differ" summary.
func parseHunks(out string) (hunks []domain.Hunk, binary bool) {
	var h *domain.Hunk
	old, cur := 0, 0
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, hunkMarker) {
			m := hunkHeader.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			hunks = append(hunks, domain.Hunk{
				OldStart: atoi(m[1]), OldLines: count(m[2]), NewStart: atoi(m[3]), NewLines: count(m[4]), Section: m[5],
			})
			h = &hunks[len(hunks)-1]
			old, cur = h.OldStart, h.NewStart
			continue
		}
		if h == nil {
			binary = binary || strings.HasPrefix(line, binaryMarker)
			continue
		}
		if line == "" {
			continue
		}
		text := line[1:]
		switch line[0] {
		case ' ':
			h.Lines = append(h.Lines, domain.DiffLine{Kind: domain.LineContext, Old: old, New: cur, Text: text})
			old++
			cur++
		case '+':
			h.Lines = append(h.Lines, domain.DiffLine{Kind: domain.LineAdded, New: cur, Text: text})
			cur++
		case '-':
			h.Lines = append(h.Lines, domain.DiffLine{Kind: domain.LineDeleted, Old: old, Text: text})
			old++
		default:
			// "\ No newline at end of file", or the next file's header.
			if !strings.HasPrefix(line, noNewline) {
				h = nil
			}
		}
	}
	return hunks, binary
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// count reads a hunk range length, which git omits when it is 1.
func count(s string) int {
	if s == "" {
		return 1
	}
	return atoi(s)
}

// sniffLen is how much of a file is checked for NUL bytes, as git does.
const sniffLen = 8000

// isBinary reports whether data looks binary.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), sniffLen)], 0) >= 0
}

// addedHunk renders a new file's content as one all-added hunk.
func addedHunk(data []byte) []domain.Hunk {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	h := domain.Hunk{NewStart: 1, NewLines: len(lines), Lines: make([]domain.DiffLine, len(lines))}
	for i, l := range lines {
		h.Lines[i] = domain.DiffLine{Kind: domain.LineAdded, New: i + 1, Text: l}
	}
	return []domain.Hunk{h}
}

// lineCount counts the lines of a text file.
func lineCount(data []byte) int {
	n := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}
