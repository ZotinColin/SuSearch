package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"

	"github.com/wlyzqm/SuSearch/internal/catalog"
	"github.com/wlyzqm/SuSearch/internal/crashlog"
	"github.com/wlyzqm/SuSearch/internal/desktop"
	"github.com/wlyzqm/SuSearch/internal/index"
	"github.com/wlyzqm/SuSearch/internal/winshell"
)

//go:generate go run -buildvcs=false ../../internal/resources

func main() {
	runtime.GOMAXPROCS(2)
	debug.SetMemoryLimit(160 << 20)
	if len(os.Args) == 2 && os.Args[1] == "--worker" {
		catalog.RunWorker()
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "--shell" {
		os.Exit(winshell.ShellRequest(os.Args[2], os.Args[3]))
	}
	if err := run(); err != nil {
		if len(os.Args) == 1 || os.Args[len(os.Args)-1] == "gui" {
			desktop.Alert(err.Error())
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
				err = winshell.ExistingIndexAccess(absolute)
				if err == nil {
					break
				}
			}
		}
		if !gui || *startup {
			return err
		}
		if errors.Is(err, os.ErrPermission) && winshell.OfferElevation(exe, absolute) {
			return nil
		}
		alternate := desktop.AlternateFolder()
		if alternate == "" {
			return nil
		}
		absolute = filepath.Join(alternate, "SuSearchData", "search.db")
	}
	// Some input methods write relative logs when the edit control gains
	// focus. Keep these away from the executable without changing CLI paths.
	if gui && runtime.GOOS == "windows" {
		_ = os.Chdir(filepath.Dir(absolute))
		release, existing, err := winshell.AcquireDesktop(absolute, !*startup)
		if err != nil || existing {
			return err
		}
		defer release()
		defer crashlog.Start(absolute).Finish()
	}
	db, err := index.Open(absolute)
	if err != nil {
		return fmt.Errorf("无法打开索引 %s\n%w\n请检查数据库文件及所在目录的读写权限。", absolute, err)
	}
	defer db.Close()
	// SQLite's temporary directory is process-wide. Configure it exactly
	// once before any worker, watcher or concurrent reader can start.
	if err := index.ConfigureSQLiteTemp(db, absolute); err != nil {
		return fmt.Errorf("无法配置索引临时目录，%w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := catalog.New(ctx, db, absolute)
	s.SetTypes(desktop.IndexTypes(filepath.Dir(absolute)))
	if gui {
		go s.Run()
		err = desktop.Run(s, *startup)
		cancel()
		s.Wait()
		return err
	}
	defer s.Close()
	return runCLI(command, flag.Args()[1:], db, s)
}
