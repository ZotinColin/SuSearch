package desktop

import (
	"testing"

	"github.com/wlyzqm/SuSearch/internal/index"
)

func TestRefreshedPosition(t *testing.T) {
	hits := func(rows string) []index.Hit {
		var result []index.Hit
		for _, row := range rows {
			result = append(result, index.Hit{Path: "合同.xlsx", Location: string(row)})
		}
		return result
	}
	for _, tc := range []struct {
		name, before, after    string
		selected, top, visible int
		wantSelected, wantTop  int
	}{
		{"scroll away from selection", "abcdef", "abcdef", 0, 3, 2, 0, 3},
		{"insert before viewport", "abcdef", "xyabcdef", 1, 3, 2, 3, 5},
		{"selection below viewport", "abcdef", "fabdec", 5, 1, 2, 0, 2},
		{"follow new arrivals at top", "abcdef", "xyabcdef", 0, 0, 2, 2, 0},
		{"first visible removed", "abcdef", "xyabdef", 0, 2, 3, 2, 4},
		{"viewport replaced", "abcdef", "fabxyz", 0, 2, 3, 1, 2},
		{"bottom clamp", "abcdef", "aef", 3, 4, 2, 2, 1},
		{"all fit", "abcdef", "afe", 0, 4, 4, 0, 0},
		{"first load", "", "ab", 0, 0, 3, 0, 0},
		{"empty", "abcdef", "", 3, 2, 2, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selected, top := refreshedPosition(hits(tc.before), hits(tc.after), tc.selected, tc.top, tc.visible)
			if selected != tc.wantSelected || top != tc.wantTop {
				t.Fatalf("selected=%d top=%d, want %d and %d", selected, top, tc.wantSelected, tc.wantTop)
			}
		})
	}
}

func TestRefreshedPositionDistinguishesFiles(t *testing.T) {
	old := []index.Hit{{Path: "a.txt", Location: "第 1 行"}, {Path: "b.txt", Location: "第 1 行"}}
	newHits := []index.Hit{{Path: "c.txt", Location: "第 1 行"}, old[0], old[1]}
	selected, top := refreshedPosition(old, newHits, 0, 1, 1)
	if selected != 1 || top != 2 {
		t.Fatalf("selected=%d top=%d, want 1 and 2", selected, top)
	}
}

func TestRefreshedPositionRepeatedLocation(t *testing.T) {
	// Some exports reuse the same row number in more than one record.
	makeRow := func(body string) index.Hit {
		return index.Hit{Path: "清单.xlsx", Location: "明细 · 第 2 行 · A 列", Body: body}
	}
	old := []index.Hit{makeRow("甲"), makeRow("乙"), makeRow("乙"), makeRow("丙")}
	newHits := append([]index.Hit{{Path: "新增.txt"}}, old...)
	selected, top := refreshedPosition(old, newHits, 2, 1, 2)
	if selected != 3 || top != 2 {
		t.Fatalf("selected=%d top=%d, want 3 and 2", selected, top)
	}
}
