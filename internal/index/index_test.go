package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func testDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	root := t.TempDir()
	db, err := Open(filepath.Join(root, "数据 #10%", "search.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = Add(db, root); err != nil {
		t.Fatal(err)
	}
	roots, err := Roots(db)
	if err != nil || len(roots) != 1 {
		t.Fatal(roots, err)
	}
	return db, roots[0]
}

func put(t *testing.T, db *sql.DB, root, name string, units ...unit) int64 {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	id, err := Register(tx, root, filepath.Join(root, name), 50, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	state, err := Store(tx, id, func(emit func(string, string) error) (string, error) {
		for _, u := range units {
			if e := emit(u[0], u[1]); e != nil {
				return "", e
			}
		}
		return "", nil
	})
	if err != nil || state != "ready" {
		t.Fatal(state, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSearch(t *testing.T) {
	db, root := testDB(t)
	put(t, db, root, "工作 文件/项目甲.txt", unit{"1", "仅合同A"}, unit{"2", "合同Ａ 由公司A履约"}, unit{"3", "仅公司A"},
		unit{"4", "带 空格 的短语"}, unit{"5", "AB---BC"}, unit{"6", "C++ ＡＢＣ１２３ Straße"})
	put(t, db, root, "合同A.md", unit{"1", "项目索引"})
	for _, tc := range []struct {
		q    Query
		n    int
		more bool
	}{
		{Query{Text: "合同A 公司A"}, 4, false},
		{Query{Text: "合同A OR 公司A", Limit: 2}, 2, true},
		{Query{Text: "合同A 公司A", Limit: 2, Offset: 2}, 2, false},
		{Query{Text: "合同A 公司A", MatchAll: true}, 1, false},
		{Query{Text: "合同A AND 公司A C++"}, 2, false},
		{Query{Text: "公司A 公司A"}, 2, false},
		{Query{Text: "“带 空格 的短语” 公司A"}, 3, false},
		{Query{Text: "合", Scope: "name"}, 1, false},
		{Query{Text: "合", Scope: "content"}, 2, false},
		{Query{Text: `path:"工作 文件" ext:txt name:项目 content:ABC`}, 1, false},
		{Query{Text: "合同A ext:txt", Ext: "md"}, 0, false},
		{Query{Text: "合同A", Ext: "md,docx"}, 1, false},
		{Query{Text: "c++ AND abc123 AND STRASSE"}, 1, false},
	} {
		hits, more, err := Search(t.Context(), db, tc.q)
		if err != nil || len(hits) != tc.n || more != tc.more {
			t.Fatalf("%+v -> %+v more=%v err=%v", tc.q, hits, more, err)
		}
		if tc.n == 4 && (hits[0].Before != "仅合同A" || hits[0].After != "仅公司A\n带 空格 的短语" || hits[1].Preview != "项目索引") {
			t.Fatalf("unexpected ranking or preview %+v", hits)
		}
	}
}

func TestRowAndLongText(t *testing.T) {
	db, root := testDB(t)
	put(t, db, root, "明细.xlsx", unit{"表 · 第 1 行", "城市\t编号\t价格"},
		unit{"表 · 第 2 行", "深圳\tC300\t78"}, unit{"表 · 第 3 行", "广州\tC300\t99"})
	hits, _, err := Search(t.Context(), db, Query{Text: "ext:xlsx 深圳 AND C300 AND 78"})
	if err != nil || len(hits) != 1 || hits[0].Location != "表 · 第 2 行 · A/B/C 列" ||
		!reflect.DeepEqual(hits[0].Headings, []string{"城市", "编号", "价格"}) {
		t.Fatal(hits, err)
	}
	var u []unit
	for i := range 340 {
		u = append(u, unit{fmt.Sprint(i), "一项"})
	}
	u = append(u, unit{"341", strings.Repeat("长", 50000) + "命中词"})
	put(t, db, root, "长文本.TXT", u...)
	hits, more, err := Search(t.Context(), db, Query{Text: "一项", Limit: 1, Offset: 339})
	if err != nil || more || len(hits) != 1 || hits[0].Location != "0" {
		t.Fatal(hits, more, err)
	}
	hits, _, err = Search(t.Context(), db, Query{Text: "命中词"})
	if err != nil || len(hits) != 1 || utf8.RuneCountInString(hits[0].Body) > 2400 || !strings.Contains(hits[0].Body, "命中词") {
		t.Fatal(hits, err)
	}
	if _, err = normalizeUnit(strings.Repeat("\ufdfa", 60000)); err == nil {
		t.Fatal("NFKC expansion limit ignored")
	}
}

func TestExtendedTypePreviews(t *testing.T) {
	db, root := testDB(t)
	for _, ext := range []string{"sql", "json", "html", "eml", "docm", "wps"} {
		put(t, db, root, "清单."+ext, unit{"第 1 行", "前文"}, unit{"第 2 行", "验收记录" + ext}, unit{"第 3 行", "后文"})
		hits, _, err := Search(t.Context(), db, Query{Text: "验收", Ext: ext})
		if err != nil || len(hits) != 1 || hits[0].Before != "前文" || hits[0].After != "后文" {
			t.Fatalf("%s context: %+v, %v", ext, hits, err)
		}
	}
	// Decoding older blocks must not overwrite text already returned to the page.
	hits, _, err := Search(t.Context(), db, Query{Text: "验收", Ext: "sql,eml"})
	if err != nil || len(hits) != 2 || hits[0].Body != "验收记录eml" || hits[1].Body != "验收记录sql" {
		t.Fatalf("mixed previews: %+v, %v", hits, err)
	}
	for _, ext := range []string{"et", "xltx"} {
		put(t, db, root, "清单."+ext, unit{"表 · 第 1 行", "项目\t编号"}, unit{"表 · 第 2 行", "样例\tC300"})
		hits, _, err := Search(t.Context(), db, Query{Text: "C300", Ext: ext})
		if err != nil || len(hits) != 1 || hits[0].Location != "表 · 第 2 行 · B 列" || !reflect.DeepEqual(hits[0].Headings, []string{"项目", "编号"}) {
			t.Fatalf("%s columns: %+v, %v", ext, hits, err)
		}
	}
}

func TestBodyFileScope(t *testing.T) {
	db, root := testDB(t)
	put(t, db, root, "旧/采购ABC.txt", unit{"旧单", "合同"})
	target := put(t, db, root, "新/采购ABC.txt", unit{"甲", "合同 深圳 广州"},
		unit{"乙", "合同 深圳"}, unit{"丙", "合同 广州"})
	put(t, db, root, "新/采购ABC.md", unit{"另单", "合同 深圳"})
	// Both AB and BC are indexed here, but the exact name filter must reject it.
	put(t, db, root, "新/采购AB-BC.txt", unit{"干扰", "合同 深圳 广州"})
	for _, tc := range []struct {
		q    Query
		want string
		more bool
	}{
		{Query{Text: "name:ABC path:/新/ content:合同", Ext: "txt"}, "丙乙甲", false},
		{Query{Text: "path:/旧/ content:合同"}, "旧单", false},
		{Query{Text: "name:ABC path:/新/ ext:txt content:合同 深圳 OR 广州", Limit: 2}, "甲丙", true},
		{Query{Text: "name:ABC path:/新/ ext:txt content:合同 深圳 OR 广州", Offset: 2, Limit: 2}, "乙", false},
		{Query{Text: "name:ABC path:/新/ ext:txt 深圳 AND 广州", Scope: "content"}, "甲", false},
		{Query{Text: "name:ABC content:合同"}, "另单丙乙甲旧单", false},
		{Query{Text: "name:ABC path:/缺失/ content:合同"}, "", false},
		{Query{Text: "name:ABC path:/新/ ext:txt ABC 深圳"}, "文件名乙甲", false},
	} {
		hits, more, err := Search(t.Context(), db, tc.q)
		var got string
		for _, hit := range hits {
			got += hit.Location
		}
		if err != nil || got != tc.want || more != tc.more {
			t.Fatalf("%+v: got %q more=%v err=%v, want %q more=%v", tc.q, got, more, err, tc.want, tc.more)
		}
	}
	// Verify that the candidate stream itself is bounded before payload reads.
	tx, err := db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	f, err := parse(Query{Text: "name:ABC path:/新/ ext:txt content:合同"})
	if err != nil {
		t.Fatal(err)
	}
	p := page{tx: tx, filter: f}
	id, found, err := p.fileScope(t.Context())
	if err != nil || !found || id != target {
		t.Fatal(id, found, err)
	}
	p.onlyFile = id
	rows, err := p.bodyCandidates(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	if err := rows.Err(); err != nil || n != 3 {
		t.Fatal(n, err)
	}
}

func TestChangeAndRollback(t *testing.T) {
	db, root := testDB(t)
	old := put(t, db, root, "清单.pdf", unit{"第 1 页", "旧内容"})
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	path := filepath.Join(root, "清单.pdf")
	if id, err := Register(tx, root, path, 50, 10, false); id != 0 || err != nil {
		t.Fatal(id, err)
	}
	id, err := Register(tx, root, path, 50, 10, true)
	if err != nil || id <= old {
		t.Fatal(id, err)
	}
	state, err := Store(tx, id, func(emit func(string, string) error) (string, error) {
		if err := emit("第 1 页", strings.Repeat("新内容", targetBlockBytes/len("新内容")+1)); err != nil {
			return "", err
		}
		return "", errors.New("解析失败")
	})
	if err != nil || state != "error" {
		t.Fatal(state, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if hits, _, err := Search(ctx, db, Query{Text: "旧内容"}); err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if hits, _, err := Search(ctx, db, Query{Text: "旧内容 新内容 清单"}); err != nil || len(hits) != 1 || hits[0].State != "error" {
		t.Fatal(hits, err)
	}
	if err = Remove(db, root); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = db.QueryRow("SELECT (SELECT count(*) FROM names)+(SELECT count(*) FROM terms)").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	cancel()
	if _, _, err = Search(ctx, db, Query{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestBatchWarnings(t *testing.T) {
	db, root := testDB(t)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	r, err := PrepareRegister(tx)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"empty", "partial"} {
		id, err := r.Register(root, filepath.Join(root, state+".pdf"), 50, 10, false)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Store(tx, id, func(emit func(string, string) error) (string, error) {
			if state == "partial" {
				if err := emit("第 1 页", strings.Repeat(" ", 4000)+"扫描结果"); err != nil {
					return "", err
				}
			}
			return "空白页", nil
		})
		if err != nil || got != state {
			t.Fatal(got, err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	hits, _, err := Search(t.Context(), db, Query{Text: "扫描"})
	if err != nil || len(hits) != 1 || hits[0].State != "partial" || !strings.Contains(hits[0].Body, "扫描结果") {
		t.Fatal(hits, err)
	}
}
