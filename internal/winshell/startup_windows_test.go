package winshell

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/index"
	"golang.org/x/sys/windows/registry"
)

// The ordinary-user Run fallback must never replace another command.
type testStartupKey map[string]string

func (k testStartupKey) GetStringValue(name string) (string, uint32, error) {
	value, ok := k[name]
	if !ok {
		return "", 0, registry.ErrNotExist
	}
	return value, registry.SZ, nil
}
func (k testStartupKey) SetStringValue(name, value string) error {
	k[name] = value
	return nil
}
func (k testStartupKey) DeleteValue(name string) error {
	delete(k, name)
	return nil
}

func TestStartupValue(t *testing.T) {
	const command = `"D:\My Apps\SuSearch.exe" --startup`
	k := testStartupKey{}
	if active, err := startupValue(k, command, readStartup); err != nil || active || len(k) != 0 {
		t.Fatal(active, err)
	}
	if active, err := startupValue(k, command, addStartup); err != nil || !active || k["SuSearch"] != command {
		t.Fatal(k, err)
	}
	if _, err := startupValue(k, "other", addStartup); err == nil || k["SuSearch"] != command {
		t.Fatal("replaced a different application's command")
	}
	if _, err := startupValue(k, "other", removeStartup); err != nil || k["SuSearch"] != command {
		t.Fatal("deleted a different application's command")
	}
	if active, err := startupValue(k, command, removeStartup); err != nil || active || len(k) != 0 {
		t.Fatal(k, err)
	}
}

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
	if err = index.ConfigureSQLiteTemp(db, dbPath); err != nil {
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
	if err = ExistingIndexAccess(dbPath); err != nil {
		t.Fatal(err)
	}
	a := AccessReport(dbPath)
	if a["index_dir_add_file"] != "ok" || a["system_temp_add_file"] == "ok" {
		t.Fatal(a)
	}
}
