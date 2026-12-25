package desktop

import "github.com/wlyzqm/SuSearch/internal/index"

// refreshedPosition keeps the preview selection and the scrolled list independent.
// Only explicit navigation should bring an off-screen selection back into view.
func refreshedPosition(oldHits, newHits []index.Hit, selected, top, visible int) (newSelected, newTop int) {
	if len(newHits) == 0 {
		return 0, 0
	}
	find := func(at int) int {
		old := &oldHits[at]
		sameLocation := func(h *index.Hit) bool {
			return h.Path == old.Path && h.Location == old.Location
		}
		// Exported records can repeat a row label. Prefer the same text and
		// occurrence, falling back to the location when the text was edited.
		occurrence := 0
		for i := 0; i < at; i++ {
			if sameLocation(&oldHits[i]) && oldHits[i].Body == old.Body {
				occurrence++
			}
		}
		fallback := -1
		for i := range newHits {
			if !sameLocation(&newHits[i]) {
				continue
			}
			if fallback < 0 {
				fallback = i
			}
			if newHits[i].Body == old.Body {
				if occurrence == 0 {
					return i
				}
				occurrence--
				fallback = i
			}
		}
		return fallback
	}
	newSelected = max(0, min(selected, len(newHits)-1))
	if selected >= 0 && selected < len(oldHits) {
		if i := find(selected); i >= 0 {
			newSelected = i
		}
	}
	// At the top, show newly indexed items as they arrive. Else anchor the
	// viewport to the first surviving visible hit, or keep its numeric offset.
	if top <= 0 {
		return newSelected, 0
	}
	visible = max(1, visible)
	newTop = top
	for i := top; i < len(oldHits) && i-top < visible; i++ {
		if pos := find(i); pos >= 0 {
			newTop = pos
			break
		}
	}
	return newSelected, max(0, min(newTop, len(newHits)-visible))
}
