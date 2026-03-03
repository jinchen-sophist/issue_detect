package diff

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
)

// ChangeType describes what happened to a file.
type ChangeType string

const (
	ChangeTypeAdd    ChangeType = "ADD"
	ChangeTypeModify ChangeType = "MODIFY"
	ChangeTypeDelete ChangeType = "DELETE"
	ChangeTypeRename ChangeType = "RENAME"
	ChangeTypeCopy   ChangeType = "COPY"
)

// Hunk represents a single @@ ... @@ block.
type Hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Header   string // the context text after @@
	Lines    []Line
}

// LineKind describes a line in a hunk.
type LineKind int

const (
	LineContext LineKind = iota
	LineAdded
	LineRemoved
)

// Line is a single line within a hunk.
type Line struct {
	Kind    LineKind
	OldLine int // 0 if not applicable
	NewLine int // 0 if not applicable
	Content string
}

// FileChange aggregates all hunks for a single file.
type FileChange struct {
	ChangeType ChangeType
	OldPath    string
	NewPath    string
	Hunks      []Hunk
	OldLineMin int
	OldLineMax int
	NewLineMin int
	NewLineMax int
}

// Parse parses a unified diff (output of git diff) and returns FileChange slices.
func Parse(raw []byte) ([]FileChange, error) {
	var changes []FileChange
	var cur *FileChange
	var curHunk *Hunk

	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	oldLine, newLine := 0, 0

	for scanner.Scan() {
		line := scanner.Text()

		switch {
		case strings.HasPrefix(line, "diff --git "):
			// Save previous
			if curHunk != nil && cur != nil {
				cur.Hunks = append(cur.Hunks, *curHunk)
				curHunk = nil
			}
			if cur != nil {
				updateMinMax(cur)
				changes = append(changes, *cur)
			}
			cur = &FileChange{ChangeType: ChangeTypeModify}

		case strings.HasPrefix(line, "new file mode"):
			if cur != nil {
				cur.ChangeType = ChangeTypeAdd
			}

		case strings.HasPrefix(line, "deleted file mode"):
			if cur != nil {
				cur.ChangeType = ChangeTypeDelete
			}

		case strings.HasPrefix(line, "rename from "):
			if cur != nil {
				cur.ChangeType = ChangeTypeRename
				cur.OldPath = strings.TrimPrefix(line, "rename from ")
			}

		case strings.HasPrefix(line, "rename to "):
			if cur != nil {
				cur.NewPath = strings.TrimPrefix(line, "rename to ")
			}

		case strings.HasPrefix(line, "copy from "):
			if cur != nil {
				cur.ChangeType = ChangeTypeCopy
				cur.OldPath = strings.TrimPrefix(line, "copy from ")
			}

		case strings.HasPrefix(line, "copy to "):
			if cur != nil {
				cur.NewPath = strings.TrimPrefix(line, "copy to ")
			}

		case strings.HasPrefix(line, "--- "):
			if cur != nil && cur.OldPath == "" {
				p := strings.TrimPrefix(line, "--- ")
				p = strings.TrimPrefix(p, "a/")
				if p != "/dev/null" {
					cur.OldPath = p
				}
			}

		case strings.HasPrefix(line, "+++ "):
			if cur != nil && cur.NewPath == "" {
				p := strings.TrimPrefix(line, "+++ ")
				p = strings.TrimPrefix(p, "b/")
				if p != "/dev/null" {
					cur.NewPath = p
				}
			}

		case strings.HasPrefix(line, "@@ "):
			if curHunk != nil && cur != nil {
				cur.Hunks = append(cur.Hunks, *curHunk)
			}
			h, err := parseHunkHeader(line)
			if err != nil {
				return nil, fmt.Errorf("parsing hunk header %q: %w", line, err)
			}
			curHunk = &h
			oldLine = h.OldStart
			newLine = h.NewStart

		default:
			if curHunk == nil {
				continue
			}
			if len(line) == 0 {
				continue
			}
			switch line[0] {
			case '+':
				curHunk.Lines = append(curHunk.Lines, Line{
					Kind:    LineAdded,
					NewLine: newLine,
					Content: line[1:],
				})
				newLine++
			case '-':
				curHunk.Lines = append(curHunk.Lines, Line{
					Kind:    LineRemoved,
					OldLine: oldLine,
					Content: line[1:],
				})
				oldLine++
			case ' ':
				curHunk.Lines = append(curHunk.Lines, Line{
					Kind:    LineContext,
					OldLine: oldLine,
					NewLine: newLine,
					Content: line[1:],
				})
				oldLine++
				newLine++
			}
		}
	}

	// Flush last hunk and file
	if curHunk != nil && cur != nil {
		cur.Hunks = append(cur.Hunks, *curHunk)
	}
	if cur != nil {
		updateMinMax(cur)
		changes = append(changes, *cur)
	}

	return changes, scanner.Err()
}

func parseHunkHeader(line string) (Hunk, error) {
	// Format: @@ -oldStart[,oldCount] +newStart[,newCount] @@ [context]
	parts := strings.SplitN(line, " ", 5)
	if len(parts) < 4 {
		return Hunk{}, fmt.Errorf("invalid hunk header: %q", line)
	}

	oldPart := strings.TrimPrefix(parts[1], "-")
	newPart := strings.TrimPrefix(parts[2], "+")

	oldStart, oldCount, err := parseRange(oldPart)
	if err != nil {
		return Hunk{}, err
	}
	newStart, newCount, err := parseRange(newPart)
	if err != nil {
		return Hunk{}, err
	}

	header := ""
	if len(parts) == 5 {
		header = parts[4]
	}

	return Hunk{
		OldStart: oldStart,
		OldCount: oldCount,
		NewStart: newStart,
		NewCount: newCount,
		Header:   header,
	}, nil
}

func parseRange(s string) (start, count int, err error) {
	if idx := strings.Index(s, ","); idx >= 0 {
		start, err = strconv.Atoi(s[:idx])
		if err != nil {
			return 0, 0, err
		}
		count, err = strconv.Atoi(s[idx+1:])
		return start, count, err
	}
	start, err = strconv.Atoi(s)
	return start, 1, err
}

func updateMinMax(fc *FileChange) {
	for _, h := range fc.Hunks {
		if fc.OldLineMin == 0 || h.OldStart < fc.OldLineMin {
			fc.OldLineMin = h.OldStart
		}
		oldEnd := h.OldStart + h.OldCount
		if oldEnd > fc.OldLineMax {
			fc.OldLineMax = oldEnd
		}
		if fc.NewLineMin == 0 || h.NewStart < fc.NewLineMin {
			fc.NewLineMin = h.NewStart
		}
		newEnd := h.NewStart + h.NewCount
		if newEnd > fc.NewLineMax {
			fc.NewLineMax = newEnd
		}
	}
}
