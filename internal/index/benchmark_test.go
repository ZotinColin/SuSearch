package index

import (
	"bufio"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wlyzqm/SuSearch/internal/doc"
)

// BenchmarkChineseTable indexes a 2 MiB CSV in a fresh database per iteration.
// This includes local extraction but excludes file generation, discovery and IPC.
// Run with go test ./internal/index -run '^$' -bench ChineseTable -benchtime=1x.
func BenchmarkChineseTable(b *testing.B) {
	root := b.TempDir()
	path := filepath.Join(root, "年度销售明细.csv")
	file, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	out := bufio.NewWriter(file)
	rng := rand.New(rand.NewPCG(802, 1))
	cities := []string{"深圳", "惠州", "东莞", "潮州", "广州", "梅州"}
	const rows = 20000
	for i := range rows {
		fmt.Fprintf(out, "合同%c,广东省%s采购中心,GD-%07d-%08d,备货数量%d,预计到货时间2026年12月%d日\n",
			'A'+rng.IntN(5), cities[rng.IntN(len(cities))], i, rng.IntN(100000000), rng.IntN(10000), 1+rng.IntN(30))
	}
	fmt.Fprintln(out, "合同A,深圳,带 空格的关键字A,末尾定位测试,GD-8888233-ABC970")
	if err = out.Flush(); err != nil {
		b.Fatal(err)
	}
	if err = file.Close(); err != nil {
		b.Fatal(err)
	}
	meta, err := os.Stat(path)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(meta.Size())
	b.ResetTimer()
	for n := range b.N {
		b.StopTimer()
		indexPath := filepath.Join(root, fmt.Sprintf("%d.sqlite3", n))
		db, err := Open(indexPath)
		if err != nil {
			b.Fatal(err)
		}
		if err = Add(db, root); err != nil {
			b.Fatal(err)
		}
		dirs, err := Roots(db)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		tx, err := db.Begin()
		if err != nil {
			b.Fatal(err)
		}
		id, err := Register(tx, dirs[0], path, meta.Size(), meta.ModTime().UnixNano(), false)
		if err != nil {
			b.Fatal(err)
		}
		state, err := Store(tx, id, func(emit func(string, string) error) (string, error) { return doc.Extract(path, emit) })
		if err != nil || state != "ready" {
			b.Fatal(state, err)
		}
		if err = tx.Commit(); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if n == b.N-1 {
			for _, query := range []struct{ term, label string }{
				{"末尾定位", "rare"}, {"GD-0000123-", "number"}, {"合同D 梅州", "union"},
			} {
				start := time.Now()
				for range 5 {
					hits, more, err := Search(b.Context(), db, Query{Text: query.term})
					if err != nil || len(hits) == 0 {
						b.Fatal(query.term, err)
					}
					if query.label == "union" {
						if !more || len(hits) != 100 {
							b.Fatal(query.term, len(hits), more)
						}
					} else if len(hits) != 1 || query.label == "rare" && !strings.HasPrefix(hits[0].Location, "第 20001 行") {
						b.Fatal(query.term, hits)
					}
				}
				b.ReportMetric(float64(time.Since(start).Microseconds())/5, "µs/"+query.label)
			}
		}
		if err = db.Close(); err != nil {
			b.Fatal(err)
		}
		if info, err := os.Stat(indexPath); err == nil {
			b.ReportMetric(float64(info.Size()), "index-B")
		}
	}
	b.ReportMetric(float64(meta.Size()), "source-B")
	b.ReportMetric(float64(rows+1)*float64(b.N)/b.Elapsed().Seconds(), "rows/s")
}
