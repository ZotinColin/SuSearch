package desktop

import (
	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/catalog"
)

type pageData struct {
	page         string
	revision     int64
	offset, rows int
	issues       []catalog.Issue
	err          error
	report       map[string]any
	size         float64
}

// Only one settings read can be outstanding. A resize or wheel burst
// changes the desired viewport without starting a query per message.
func (a *window) readPage() {
	switch a.page {
	case "issues":
		a.pageOffset = clamp(a.pageOffset, 0, a.state.Issues-a.pageRows())
		if a.issueOffset != a.pageOffset {
			a.issues = nil
		}
	case "roots":
		a.pageOffset = clamp(a.pageOffset, 0, len(a.state.Roots)-a.pageRows())
	case "diagnose":
	default:
		return
	}
	if a.readingPage != nil {
		return
	}
	p := pageData{page: a.page, revision: a.state.Revision, offset: a.pageOffset, rows: a.pageRows()}
	out := make(chan pageData, 1)
	a.readingPage = out
	s, hwnd := a.service, a.hwnd
	go func() {
		switch p.page {
		case "issues":
			p.issues, p.err = s.Issues(p.offset, p.rows)
		case "roots":
			p.size = catalog.FileSize(s.Path()) + catalog.FileSize(s.Path()+"-wal")
		case "diagnose":
			p.report = collectReport(s)
		}
		out <- p
		if s.Context().Err() == nil {
			win.PostMessage(hwnd, pageReady, 0, 0)
		}
	}()
}

func (a *window) receivePage() {
	select {
	case p := <-a.readingPage:
		a.readingPage = nil
		if p.page != a.page || p.page == "issues" && (p.offset != a.pageOffset || p.rows != a.pageRows()) {
			a.readPage()
			return
		}
		switch p.page {
		case "issues":
			a.issueOffset = p.offset
			a.issues = p.issues
			if p.err != nil {
				a.flash(p.err.Error())
			}
		case "roots":
			a.indexSize = p.size
		case "diagnose":
			a.showReport(p.report)
		}
		if p.page != "diagnose" && p.revision != a.state.Revision {
			a.readPage()
		}
		a.redraw()
	default:
	}
}
