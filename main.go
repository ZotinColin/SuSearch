package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/wlyzqm/SuSearch/internal/index"
	"github.com/wlyzqm/SuSearch/internal/release"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

//go:generate go run -buildvcs=false ./internal/resources
const version = release.Version

func main() {
	runtime.GOMAXPROCS(2)
	debug.SetMemoryLimit(160 << 20)
	if len(os.Args) == 2 && os.Args[1] == "--worker" {
		runWorker()
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "--shell" {
		os.Exit(shellRequest(os.Args[2], os.Args[3]))
	}
	if err := run(); err != nil {
		if len(os.Args) == 1 || os.Args[len(os.Args)-1] == "gui" {
			alert(err.Error())
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}
func run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := flag.String("db", filepath.Join(filepath.Dir(exe), "SuSearchData", "search.db"), "索引位置")
	startup := flag.Bool("startup", false, "登录后启动到系统托盘")
	flag.Parse()
	command := flag.Arg(0)
	gui := command == "" || command == "gui"
	absolute, err := filepath.Abs(*path)
	if err != nil {
		return err
	}
	for {
		dir := filepath.Dir(absolute)
		err = os.MkdirAll(dir, 0700)
		if err == nil {
			var f *os.File
			if f, err = os.CreateTemp(dir, ".write-*"); err == nil {
				f.Close()
				os.Remove(f.Name())
				err = existingIndexAccess(absolute)
				if err == nil {
					break
				}
			}
		}
		if !gui || *startup {
			return err
		}
		if errors.Is(err, os.ErrPermission) && offerElevation(exe, absolute) {
			return nil
		}
		alternate := alternateFolder()
		if alternate == "" {
			return nil
		}
		absolute = filepath.Join(alternate, "SuSearchData", "search.db")
	}
	// Some input methods write relative logs when the edit control gains
	// focus. Keep these away from the executable without changing CLI paths.
	if gui && runtime.GOOS == "windows" {
		_ = os.Chdir(filepath.Dir(absolute))
		release, existing, err := acquireDesktop(absolute, !*startup)
		if err != nil || existing {
			return err
		}
		defer release()
	}
	db, err := index.Open(absolute)
	if err != nil {
		return fmt.Errorf("无法打开索引 %s\n%w\n请检查数据库文件及所在目录的读写权限。", absolute, err)
	}
	defer db.Close()
	// SQLite's temporary directory is process-wide. Configure it exactly
	// once before any worker, watcher or concurrent reader can start.
	if err := configureSQLiteTemp(db, absolute); err != nil {
		return fmt.Errorf("无法配置索引临时目录，%w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := newService(ctx, db, absolute)
	defer s.worker.stop()
	if gui {
		go s.loop()
		err = desktop(s, *startup)
		cancel()
		<-s.stopped
		return err
	}
	args := flag.Args()[1:]
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	out.SetEscapeHTML(false)
	switch command {
	case "index", "refresh", "retry":
		retry := command
		for _, arg := range args {
			switch arg {
			case "--retry", "--failed":
				retry = "failed"
			case "--all":
				retry = "all"
			default:
				if err := index.Add(db, arg); err != nil {
					return err
				}
			}
		}
		if command == "retry" && retry == "retry" {
			retry = "failed"
		}
		if err := s.sync(retry, nil); err != nil {
			return err
		}
		for {
			more, err := s.batch()
			if err != nil {
				return err
			}
			if !more {
				break
			}
		}
		s.finish()
		return out.Encode(s.report())
	case "remove":
		for _, path := range args {
			if err := index.Remove(db, path); err != nil {
				return err
			}
		}
		return nil
	case "search":
		q := index.Query{Scope: "all", Limit: 100}
		var words []string
		for i := 0; i < len(args); i++ {
			arg := args[i]
			switch arg {
			case "--json":
			case "--all", "--and":
				q.MatchAll = true
			case "--scope", "--ext", "--limit", "--offset":
				i++
				if i >= len(args) {
					return errors.New("缺少查询参数")
				}
				switch arg {
				case "--scope":
					q.Scope = args[i]
				case "--ext":
					q.Ext = args[i]
				case "--limit":
					fmt.Sscan(args[i], &q.Limit)
				case "--offset":
					fmt.Sscan(args[i], &q.Offset)
				}
			default:
				words = append(words, arg)
			}
		}
		q.Text = strings.Join(words, " ")
		hits, more, err := index.Search(ctx, db, q)
		if err != nil {
			return err
		}
		return out.Encode(map[string]any{"hits": hits, "more": more})
	case "roots":
		roots, err := index.Roots(db)
		if err != nil {
			return err
		}
		return out.Encode(roots)
	case "status", "diagnose":
		return out.Encode(s.report())
	case "issues":
		items, err := s.issues(0, 500)
		if err != nil {
			return err
		}
		return out.Encode(items)
	default:
		return errors.New("命令可选 gui / index / refresh / remove / retry / roots / status / search / issues / diagnose")
	}
}

func configureSQLiteTemp(db *sql.DB, path string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	dir := strings.ReplaceAll(filepath.Dir(path), "'", "''")
	_, err := db.Exec("PRAGMA temp_store_directory = '" + dir + "'")
	return err
}
