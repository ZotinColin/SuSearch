package index

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/wlyzqm/SuSearch/internal/filetype"
)

type Hit struct {
	FileID                      int64  `json:"-"`
	Cursor                      string `json:"-"`
	Path, Location, Body, State string
	MtimeNS                     int64
	Before, After, Preview      string
	Headings                    []string
}

type page struct {
	filter
	tx          *sql.Tx
	skip, limit int
	hits        []Hit
	more        bool
	onlyFile    int64
	firstBlock  blockDecoder
}

func Search(ctx context.Context, db *sql.DB, q Query) ([]Hit, bool, error) {
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.Offset < 0 || q.Limit < 1 || q.Limit > 1000 {
		return nil, false, errors.New("每页 1–1000 条，偏移不能为负数")
	}
	f, err := parse(q)
	if err != nil {
		return nil, false, err
	}
	if q.Ext != "" {
		selected := formats(q.Ext)
		if len(f.ext) > 0 {
			selected = slices.DeleteFunc(selected, func(s string) bool { return !slices.Contains(f.ext, s) })
		}
		if len(selected) == 0 {
			return []Hit{}, false, nil
		}
		f.ext = selected
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	p := page{filter: f, tx: tx, skip: q.Offset, limit: q.Limit, hits: make([]Hit, 0, q.Limit)}
	names := len(f.content) == 0 && (q.Scope != "content" || len(f.groups) == 0)
	bodies := len(f.content) > 0 || (len(f.groups) > 0 && q.Scope != "name")
	// Only explicit file constraints apply to both passes. An unqualified
	// keyword can match a document whose name contains none of the words.
	if bodies && (len(f.name) > 0 || len(f.path) > 0) {
		var found bool
		p.onlyFile, found, err = p.fileScope(ctx)
		if err != nil || !found {
			return p.hits, false, err
		}
	}
	// Full matches precede partial matches. Names lead within each pass.
	for _, partial := range []bool{false, true} {
		if partial && len(f.groups) < 2 {
			break
		}
		if names && !p.more {
			err = p.names(ctx, partial)
		}
		if err == nil && bodies && !p.more {
			err = p.bodies(ctx, partial)
		}
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		if err != nil {
			return nil, false, err
		}
		if p.more {
			break
		}
	}
	return p.hits, p.more, nil
}

// Do not generate previews or extract a second page to determine pagination.
func (p *page) accept() bool {
	if p.skip > 0 {
		p.skip--
		return false
	}
	p.more = len(p.hits) == p.limit
	return !p.more
}

func (p *page) candidates(ctx context.Context, table, where, order, expr string) (*sql.Rows, error) {
	var args []any
	var clauses []string
	if expr != "" {
		clauses = append(clauses, where+" MATCH ?")
		args = append(args, expr)
	}
	if where == "terms" && p.onlyFile != 0 {
		// The low eight bits select a row inside the block. Let FTS5 seek
		// directly to the matching file's range even for very common words.
		clauses = append(clauses, `terms.rowid BETWEEN
			(SELECT min(id) << 8 FROM blocks WHERE file_id=?) AND
			(SELECT (max(id) << 8) + 255 FROM blocks WHERE file_id=?)`)
		args = append(args, p.onlyFile, p.onlyFile)
	}
	if len(p.ext) > 0 {
		clauses = append(clauses, "f.ext IN (?"+strings.Repeat(",?", len(p.ext)-1)+")")
		for _, v := range p.ext {
			args = append(args, v)
		}
	}
	if len(clauses) > 0 {
		table += " WHERE " + strings.Join(clauses, " AND ")
	}
	return p.tx.QueryContext(ctx, table+" ORDER BY "+order+" DESC", args...)
}

func (p *page) fileCandidates(ctx context.Context, columns, expr string) (*sql.Rows, error) {
	from, order := "files f", "f.id"
	if expr != "" {
		from, order = "names CROSS JOIN files f ON f.id=names.rowid", "names.rowid"
	}
	return p.candidates(ctx, "SELECT "+columns+" FROM "+from, "names", order, expr)
}

// fileScope returns the sole eligible file's ID or zero for multiple matches.
// Stop at the second verified file so broad filters don't build a large ID list.
func (p *page) fileScope(ctx context.Context) (int64, bool, error) {
	rows, err := p.fileCandidates(ctx, "f.id,f.path,f.name", expression(p.name))
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var only int64
	for rows.Next() {
		var id int64
		var path, name string
		if err := rows.Scan(&id, &path, &name); err != nil {
			return 0, false, err
		}
		if !p.fileMatch(path, name) {
			continue
		}
		if only != 0 {
			return 0, true, nil
		}
		only = id
	}
	return only, only != 0, rows.Err()
}

func (p *page) names(ctx context.Context, partial bool) error {
	rows, err := p.fileCandidates(ctx, "f.id,f.path,f.name,f.state,f.mtime_ns", p.probes(p.name, partial))
	if err != nil {
		return err
	}
	defer rows.Close()
	for !p.more && rows.Next() {
		var hit Hit
		var id int64
		if err = rows.Scan(&id, &hit.Path, &hit.Body, &hit.State, &hit.MtimeNS); err != nil {
			return err
		}
		if !p.fileMatch(hit.Path, hit.Body) || !p.matches(fold(hit.Body), partial) || !p.accept() {
			continue
		}
		hit.FileID, hit.Location = id, "文件名"
		if hit.State == "ready" || hit.State == "partial" {
			first, err := p.firstUnitBlock(ctx, id)
			if err != nil {
				return err
			}
			hit.Preview = preview(first)
		}
		p.hits = append(p.hits, hit)
	}
	return rows.Err()
}

func (p *page) firstUnitBlock(ctx context.Context, id int64) ([]rawUnit, error) {
	var blob []byte
	err := p.tx.QueryRowContext(ctx, "SELECT payload FROM blocks WHERE file_id=? ORDER BY id LIMIT 1", id).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p.firstBlock.decode(blob)
}

func (p *page) bodyCandidates(ctx context.Context, partial bool) (*sql.Rows, error) {
	from := "SELECT terms.rowid FROM terms"
	if len(p.ext) > 0 {
		from += " CROSS JOIN blocks b ON b.id=(terms.rowid >> 8) CROSS JOIN files f ON f.id=b.file_id"
	}
	return p.candidates(ctx, from, "terms", "terms.rowid", p.probes(p.content, partial))
}

func (p *page) bodies(ctx context.Context, partial bool) error {
	// Traverse the inverted list in block order, fetching a compressed block
	// just once even when many individual spreadsheet rows match in it.
	rows, err := p.bodyCandidates(ctx, partial)
	if err != nil {
		return err
	}
	defer rows.Close()
	const lookup = `SELECT f.id,f.path,f.name,f.ext,f.state,f.mtime_ns,b.payload
        FROM blocks b JOIN files f ON f.id=b.file_id WHERE b.id=?`
	fetch, err := p.tx.PrepareContext(ctx, lookup)
	if err != nil {
		return err
	}
	defer fetch.Close()
	var blockID, fileID, headingID int64
	var base Hit
	var ext string
	var units, first []rawUnit
	var decoder blockDecoder
	words := slices.Concat(p.words, p.content)
	for !p.more && rows.Next() {
		var rowid int64
		if err = rows.Scan(&rowid); err != nil {
			return err
		}
		if blockID != rowid>>8 {
			blockID = rowid >> 8
			units = nil
			var name string
			var blob []byte
			err = fetch.QueryRowContext(ctx, blockID).Scan(&fileID, &base.Path, &name, &ext, &base.State, &base.MtimeNS, &blob)
			if err != nil {
				return err
			}
			if !p.fileMatch(base.Path, name) {
				continue
			}
			units, err = decoder.decode(blob)
			if err != nil {
				return err
			}
		}
		i := int(rowid & 255)
		if i >= len(units) {
			continue
		}
		body := string(units[i][1])
		normalized := fold(body)
		if !p.matches(normalized, partial) || !containsAll(normalized, p.content) || !p.accept() {
			continue
		}
		hit := base
		hit.FileID, hit.Cursor = fileID, documentCursor(rowid, 0)
		loc := string(units[i][0])
		hit.Location = loc
		hit.Body = excerpt(body, normalized, words)
		switch {
		case filetype.IsTable(ext):
			hit.Location += columns(ctx, body, words)
			if hit.Body == body {
				if headingID != fileID {
					first, err = p.firstUnitBlock(ctx, fileID)
					if err != nil {
						return err
					}
					headingID = fileID
				}
				hit.Headings = headings(first, loc, body)
			}
		case filetype.HasContext(ext):
			if hit.Body == body {
				hit.Before, hit.After = neighbors(units, i)
			}
		}
		p.hits = append(p.hits, hit)
	}
	return rows.Err()
}
