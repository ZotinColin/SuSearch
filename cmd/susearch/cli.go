package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/wlyzqm/SuSearch/internal/catalog"
	"github.com/wlyzqm/SuSearch/internal/index"
)

func runCLI(command string, args []string, db *sql.DB, s *catalog.Service) error {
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
		if err := s.SyncOnce(retry); err != nil {
			return err
		}
		return out.Encode(s.Report())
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
		hits, more, err := s.Search(s.Context(), q)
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
		return out.Encode(s.Report())
	case "issues":
		items, err := s.Issues(0, 500)
		if err != nil {
			return err
		}
		return out.Encode(items)
	default:
		return errors.New("命令可选 gui / index / refresh / remove / retry / roots / status / search / issues / diagnose")
	}
}
