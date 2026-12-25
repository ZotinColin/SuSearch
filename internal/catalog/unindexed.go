package catalog

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/wlyzqm/SuSearch/internal/filetype"
)

// UnindexedStats is the sum of the last root walks for the current selection.
// It excludes parse failures: those files already have searchable names.
type UnindexedStats struct {
	Files       int           `json:"files"`
	Bytes       int64         `json:"bytes"`
	Disabled    int           `json:"disabled"`
	Unsupported int           `json:"unsupported"`
	Roots       int           `json:"roots"`
	Partial     bool          `json:"partial"`
	ByType      []SkippedType `json:"by_type"`
}

type SkippedType struct {
	Ext    string `json:"ext"`
	Reason string `json:"reason"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
}

const (
	maxUnknownTypes = 64
	otherType       = "(other)"
	noType          = "(none)"
)

// Dotfiles, numeric identifiers and unusual suffixes must not expose names
// or arbitrary user text in an exported report.
func skipExtension(name, ext string) string {
	if filetype.Supported(ext) {
		return ext
	}
	if ext == "" || strings.HasPrefix(name, ".") && !strings.Contains(name[1:], ".") {
		return noType
	}
	if len(ext) <= 12 {
		letter := false
		for _, c := range ext {
			if c >= 'a' && c <= 'z' {
				letter = true
			} else if c < '0' || c > '9' {
				return otherType
			}
		}
		if letter {
			return ext
		}
	}
	return otherType
}

// One immutable histogram per scanned root, without a path per skipped file.
// Known, disabled types always have their own counters, even after overflow.
type rootStats struct {
	types   filetype.Selection
	partial bool
	unknown int
	counts  map[string]*SkippedType
}

func (r *rootStats) add(ext string, files int, bytes int64) {
	if r.counts == nil {
		r.counts = make(map[string]*SkippedType)
	}
	item := r.counts[ext]
	if item == nil {
		reason := "unsupported"
		if filetype.Supported(ext) {
			reason = "disabled"
		} else if ext != noType && ext != otherType {
			if r.unknown >= maxUnknownTypes {
				r.add(otherType, files, bytes)
				return
			}
			r.unknown++
		}
		ext = strings.Clone(ext)
		item = &SkippedType{Ext: ext, Reason: reason}
		r.counts[ext] = item
	}
	item.Files += files
	item.Bytes += bytes
}

func (s *Service) unindexedStats(roots []string) UnindexedStats {
	types := filetype.Selection(s.requested.Load())
	s.mu.Lock()
	skipped := maps.Clone(s.skipped)
	s.mu.Unlock()

	result := UnindexedStats{ByType: []SkippedType{}}
	var all rootStats
	for _, root := range roots {
		r, ok := skipped[root]
		if !ok || r.types != types {
			result.Partial = true
			continue
		}
		result.Roots++
		result.Partial = result.Partial || r.partial
		for _, ext := range slices.Sorted(maps.Keys(r.counts)) {
			n := r.counts[ext]
			all.add(ext, n.Files, n.Bytes)
		}
	}
	for _, n := range all.counts {
		result.Files += n.Files
		result.Bytes += n.Bytes
		if n.Reason == "disabled" {
			result.Disabled += n.Files
		} else {
			result.Unsupported += n.Files
		}
		result.ByType = append(result.ByType, *n)
	}
	slices.SortFunc(result.ByType, func(a, b SkippedType) int {
		return cmp.Or(cmp.Compare(b.Files, a.Files), cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Ext, b.Ext))
	})
	return result
}
