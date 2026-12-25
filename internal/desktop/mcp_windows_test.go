package desktop

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/agent"
	"github.com/wlyzqm/SuSearch/internal/catalog"
	"github.com/wlyzqm/SuSearch/internal/index"
)

func TestMCPPreferencesAndRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "search.db")
	db, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := catalog.New(t.Context(), db, path)
	defer s.Close()
	a := &window{service: s}
	defer func() { a.mcp.Close() }()
	if err := a.loadSettings(); err != nil || a.mcp.Active() || a.prefs.MCPEnabled {
		t.Fatal("MCP must be off by default", err)
	}
	if err := a.toggleMCP(); err != nil || !a.mcp.Active() {
		t.Fatal("enable", err)
	}
	saved, err := loadPreferences(dir)
	if err != nil || saved != a.prefs || !saved.MCPEnabled {
		t.Fatal("MCP setting lost", err)
	}
	key, err := agent.Token(saved.MCPToken)
	if err != nil || len(key) != 43 {
		t.Fatal("cannot decrypt token", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil || strings.Contains(string(data), key) || strings.Contains(codexMCP, key) {
		t.Fatal("token must stay out of settings and copied configuration", err)
	}
	if _, err := agent.Token("invalid"); err == nil {
		t.Fatal("invalid token accepted")
	}
	b := &window{service: s, loginStart: true}
	defer func() { b.mcp.Close() }()
	if err := b.loadSettings(); err == nil || b.mcp.Active() {
		t.Fatal("second listener must not start")
	}
	a.mcp.Close()
	if err := b.loadSettings(); err != nil || !b.mcp.Active() {
		t.Fatal("restart at login", err)
	}
	if existing, err := agent.Token(b.prefs.MCPToken); err != nil || existing != key {
		t.Fatal("unexpected rotation on restart")
	}
	if err := b.toggleMCP(); err != nil || b.mcp.Active() {
		t.Fatal("disable", err)
	}
	if p, err := loadPreferences(dir); err != nil || p.MCPToken != "" || p.MCPEnabled {
		t.Fatal("setting was not removed", err)
	}
	if err := b.toggleMCP(); err != nil {
		t.Fatal("re-enable", err)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, agent.URL, nil)
	r.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("old token not revoked", resp.Status)
	}
	// Opening the page and painting it must not change the running server.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		t.Fatal("no DC")
	}
	defer win.DeleteDC(dc)
	for _, size := range [][3]int{{700, 420, 96}, {820, 510, 120}, {1184, 744, 144}, {960, 540, 192}} {
		b.canvas = canvas{dc: dc, dpi: size[2], fonts: map[int]win.HFONT{}, icons: map[sprite]win.HBITMAP{}, brushes: map[color]win.HBRUSH{}}
		b.width, b.height = size[0], size[1]
		saved := win.SaveDC(dc)
		b.drawPreferences()
		b.changeSetting(5)
		if b.page != "mcp" {
			t.Fatal(b.page)
		}
		b.targets = nil
		b.settings()
		if len(b.targets) != 5 {
			t.Fatal("missing controls", len(b.targets))
		}
		for _, c := range b.targets {
			if c.y < 56 || c.x < 0 || c.y+c.h > b.height-bottom || c.x+c.w > b.width || b.hit(c.x+c.w/2, c.y+c.h/2) != c.id {
				t.Fatalf("size=%v target=%+v", size, c)
			}
		}
		win.RestoreDC(dc, saved)
		b.release()
	}
}
