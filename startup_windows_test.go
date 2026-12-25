package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/index"
)

// Exercise the real shell link interfaces in an isolated directory. Nothing
// is installed into the caller's Startup folder or registry.
func TestStartupLink(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	win.OleInitialize()
	defer win.OleUninitialize()
	dir := t.TempDir()
	link := filepath.Join(dir, "SuSearch.lnk")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range []string{filepath.Join(filepath.Dir(exe), "SuSearchData", "search.db"), filepath.Join(dir, "资料 & 项目", "search.db")} {
		if !strings.HasSuffix(loginArgs(exe, db), "--startup") {
			t.Fatal(loginArgs(exe, db))
		}
		if err = updateStartupLink(link, exe, db, true); err != nil {
			t.Fatal(err)
		}
		if on, e := startupLinkState(link, exe, db); e != nil || !on {
			t.Fatal(on, e)
		}
		if err = updateStartupLink(link, exe, db+"-other", true); err == nil {
			t.Fatal("replaced a different startup command")
		}
		if err = updateStartupLink(link, exe, db+"-other", false); err != nil {
			t.Fatal(err)
		}
		if on, e := startupLinkState(link, exe, db); e != nil || !on {
			t.Fatal(on, e)
		}
		if err = updateStartupLink(link, exe, db, false); err != nil {
			t.Fatal(err)
		}
		if _, e := os.Stat(link); !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
}

func TestStatusbarRowClipping(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		t.Fatal("cannot create a memory DC")
	}
	defer win.DeleteDC(dc)
	for _, dpi := range []int{96, 120, 144, 192} {
		a := window{canvas: canvas{dc: dc, dpi: dpi, fonts: map[int]win.HFONT{}, icons: map[sprite]win.HBITMAP{}, brushes: map[color]win.HBRUSH{}}, width: 900}
		a.hits = make([]index.Hit, 18)
		saved := win.SaveDC(dc)
		for _, height := range []int{510, 539, 697, 720, 744} {
			a.height = height
			a.targets = nil
			a.list()
			a.statusbar()
			if a.hit(30, 117) != "row:0" {
				t.Fatal("no first row")
			}
			for y := height - bottom; y < height; y++ {
				for _, x := range []int{21, 170, 405, 568} {
					if id := a.hit(x, y); strings.HasPrefix(id, "row:") {
						t.Fatalf("DPI %d, height %d: %d,%d hits %s", dpi, height, x, y, id)
					}
				}
			}
			if a.hit(a.width-44, height-18) != "preferences" {
				t.Fatal("settings button unclickable")
			}
		}
		win.RestoreDC(dc, saved)
		a.release()
	}
}

func TestSQLiteScratchWithUnavailableTEMP(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "用户's 资料", "index.db")
	unavailable := filepath.Join(dir, "no such TEMP")
	t.Setenv("TMP", unavailable)
	t.Setenv("TEMP", unavailable)
	db, err := index.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err = configureSQLiteTemp(db, dbPath); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("PRAGMA temp_store_directory = ''")
	var scratch string
	if err = db.QueryRow("PRAGMA temp_store_directory").Scan(&scratch); err != nil || scratch != filepath.Dir(dbPath) {
		t.Fatal(scratch, err)
	}
	// Exceed a small disk-backed temp pager cache. This exercises the
	// Win32 VFS without changing Office's inherited TMP and TEMP.
	if _, err = db.Exec(`CREATE TEMP TABLE spill(payload BLOB);
		PRAGMA temp.cache_size=-64;
		WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1024)
		INSERT INTO spill SELECT zeroblob(4096) FROM n`); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("TMP") != unavailable || os.Getenv("TEMP") != unavailable {
		t.Fatal("changed caller's temporary directory")
	}
	if err = existingIndexAccess(dbPath); err != nil {
		t.Fatal(err)
	}
	a := accessReport(dbPath)
	if a["index_dir_add_file"] != "ok" || a["system_temp_add_file"] == "ok" {
		t.Fatal(a)
	}
}
