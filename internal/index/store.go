// Package index stores searchable file names and document units in SQLite.
package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/golang/snappy"
	_ "modernc.org/sqlite"
)

const SchemaVersion = 2

const schema = `
CREATE TABLE IF NOT EXISTS roots (path TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS files (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  root TEXT NOT NULL REFERENCES roots(path) ON DELETE CASCADE,
  path TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL, ext TEXT NOT NULL, size INTEGER NOT NULL, mtime_ns INTEGER NOT NULL,
  state TEXT NOT NULL DEFAULT 'pending', message TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS by_type ON files(ext);
CREATE INDEX IF NOT EXISTS by_root ON files(root);
CREATE INDEX IF NOT EXISTS by_state ON files(state, id);
CREATE TABLE IF NOT EXISTS blocks (
  id INTEGER PRIMARY KEY AUTOINCREMENT, file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  payload BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS by_file ON blocks(file_id);
CREATE VIRTUAL TABLE IF NOT EXISTS names USING fts5(
  grams, tokenize='trigram case_sensitive 1', detail=none, content='', contentless_delete=1
);
CREATE VIRTUAL TABLE IF NOT EXISTS terms USING fts5(
  grams, tokenize='trigram case_sensitive 1', detail=none, content='', contentless_delete=1
);
CREATE TRIGGER IF NOT EXISTS drop_names AFTER DELETE ON files BEGIN
  DELETE FROM names WHERE rowid=old.id;
END;
CREATE TRIGGER IF NOT EXISTS drop_terms AFTER DELETE ON blocks BEGIN
  DELETE FROM terms WHERE rowid BETWEEN (old.id << 8) AND ((old.id << 8) + 255);
END;
`

// Open reserves the writer at Begin. Read-only transactions use a WAL
// snapshot, so searching while a large document is being indexed stays cheap.
func Open(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return nil, err
	}
	file := filepath.ToSlash(absolute)
	if !strings.HasPrefix(file, "/") {
		file = "/" + file
	}
	uri := url.URL{Scheme: "file", Path: file}
	options := url.Values{"_txlock": {"immediate"}, "_busy_timeout": {"5000"}, "_pragma": {
		"foreign_keys=ON", "cache_size=-8192", "temp_store=FILE", "mmap_size=0",
		"synchronous=NORMAL", "journal_size_limit=8388608",
	}}
	uri.RawQuery = options.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	if err = initialize(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func initialize(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != 0 && version != SchemaVersion {
		return fmt.Errorf("不支持此索引版本 %d", version)
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	if version == SchemaVersion {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(schema); err != nil {
		return err
	}
	if _, err = tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", SchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

type queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

func Roots(db *sql.DB) ([]string, error) { return roots(db) }

func roots(db queryer) ([]string, error) {
	rows, err := db.Query("SELECT path FROM roots ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var path string
		if err = rows.Scan(&path); err != nil {
			return nil, err
		}
		result = append(result, path)
	}
	return result, rows.Err()
}

func directory(folder string) (string, error) {
	path, err := filepath.Abs(folder)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real, nil
	}
	// The user may still remove a folder when the drive is offline.
	return path, nil
}

func Add(db *sql.DB, folder string) error {
	folder, err := directory(folder)
	if err != nil {
		return err
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return fmt.Errorf("目录不可用  %s", folder)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	existing, err := roots(tx)
	if err != nil {
		return err
	}
	for _, path := range existing {
		rel, err := filepath.Rel(path, folder)
		if err != nil {
			continue
		} // Distinct volumes on Windows.
		if rel == "." {
			return nil
		}
		parent, err := filepath.Rel(folder, path)
		if filepath.IsLocal(rel) || err == nil && filepath.IsLocal(parent) {
			return fmt.Errorf("与现有索引目录重叠  %s", path)
		}
	}
	if _, err = tx.Exec("INSERT INTO roots(path) VALUES (?)", folder); err != nil {
		return err
	}
	return tx.Commit()
}

func Remove(db *sql.DB, folder string) error {
	folder, err := directory(folder)
	if err != nil {
		return err
	}
	return RemoveRoot(context.Background(), db, folder)
}

// RemoveRoot takes the stored path from Roots, without probing a possibly
// offline drive. Readers see the entire old root until the transaction commits.
func RemoveRoot(ctx context.Context, db *sql.DB, root string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last bool
	err = tx.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM roots WHERE path<>?) FROM roots WHERE path=?", root, root).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if last {
		// No postings need to survive. Clear both contentless indexes before
		// the delete triggers run, avoiding a tombstone per document unit.
		if _, err = tx.ExecContext(ctx, "INSERT INTO terms(terms) VALUES('delete-all'); INSERT INTO names(names) VALUES('delete-all')"); err != nil {
			return err
		}
	}
	// Bound SQLite's list of file IDs per cascading DELETE. Keep one
	// transaction so cancellation cannot leave a half-removed directory.
	const batchSize = 128
	for {
		result, err := tx.ExecContext(ctx, "DELETE FROM files WHERE id IN (SELECT id FROM files WHERE root=? LIMIT ?)", root, batchSize)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n < batchSize {
			break
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM roots WHERE path=?", root); err != nil {
		return err
	}
	return tx.Commit()
}

// Registrar reuses one set of prepared statements for a scan batch.
// Commit or rollback of the parent transaction closes the statements.
type Registrar struct {
	lookup, remove, insert, names *sql.Stmt
}

func PrepareRegister(tx *sql.Tx) (*Registrar, error) {
	var r Registrar
	var err error
	if r.lookup, err = tx.Prepare("SELECT id,size,mtime_ns FROM files WHERE path=?"); err != nil {
		return nil, err
	}
	if r.remove, err = tx.Prepare("DELETE FROM files WHERE id=?"); err != nil {
		return nil, err
	}
	if r.insert, err = tx.Prepare("INSERT INTO files(root,path,name,ext,size,mtime_ns) VALUES (?,?,?,?,?,?)"); err != nil {
		return nil, err
	}
	if r.names, err = tx.Prepare("INSERT INTO names(rowid,grams) VALUES (?,?)"); err != nil {
		return nil, err
	}
	return &r, nil
}

// Register handles a single notification outside a scan batch.
func Register(tx *sql.Tx, root, path string, size, mtimeNS int64, force bool) (int64, error) {
	r, err := PrepareRegister(tx)
	if err != nil {
		return 0, err
	}
	defer r.lookup.Close()
	defer r.remove.Close()
	defer r.insert.Close()
	defer r.names.Close()
	return r.Register(root, path, size, mtimeNS, force)
}

// Register returns zero when the metadata has not changed. Replacements get
// new IDs so a pending document cannot acquire an older version's text.
func (r *Registrar) Register(root, path string, size, mtimeNS int64, force bool) (int64, error) {
	var id, oldSize, oldMtime int64
	err := r.lookup.QueryRow(path).Scan(&id, &oldSize, &oldMtime)
	if err == nil {
		if !force && oldSize == size && oldMtime == mtimeNS {
			return 0, nil
		}
		if _, err = r.remove.Exec(id); err != nil {
			return 0, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	name := filepath.Base(path)
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	result, err := r.insert.Exec(root, path, name, ext, size, mtimeNS)
	if err != nil {
		return 0, err
	}
	id, err = result.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = r.names.Exec(id, indexed(fold(name)))
	return id, err
}

func writeBlock(blocks, postings *sql.Stmt, id int64, units []unit, terms []string) error {
	result, err := blocks.Exec(id, snappy.Encode(nil, pack(units)))
	if err != nil {
		return err
	}
	block, err := result.LastInsertId()
	if err != nil {
		return err
	}
	// A multi-row INSERT asks FTS5 for a savepoint, flushing its pending
	// postings and merging tiny segments after nearly every block.
	// The posting's low byte selects one unit in this block.
	for i, grams := range terms {
		if _, err = postings.Exec(block<<8|int64(i), grams); err != nil {
			return err
		}
	}
	return nil
}

// Pack repeated column names, JSON keys and SQL statements together. The target
// controls Snappy's compression window, not the granularity of the FTS postings.
// The 8-bit row selector still caps each block at 256 units.
const targetBlockBytes = 16 << 10

// Store streams one pending file. Extraction failures keep the name searchable
// and discard incomplete blocks. Database failures must abort the transaction.
func Store(tx *sql.Tx, id int64, extract func(emit func(location, body string) error) (string, error)) (string, error) {
	var units []unit
	var terms []string
	insertBlock, err := tx.Prepare("INSERT INTO blocks(file_id,payload) VALUES (?,?)")
	if err != nil {
		return "", err
	}
	defer insertBlock.Close()
	insertPosting, err := tx.Prepare("INSERT INTO terms(rowid,grams) VALUES (?,?)")
	if err != nil {
		return "", err
	}
	defer insertPosting.Close()
	var writeErr error
	length, blocks := 0, 0
	flush := func() error {
		writeErr = writeBlock(insertBlock, insertPosting, id, units, terms)
		clear(units)
		clear(terms)
		units, terms = units[:0], terms[:0]
		length = 0
		blocks++
		return writeErr
	}
	warning, err := extract(func(location, body string) error {
		if strings.TrimSpace(body) == "" {
			return nil
		}
		if len(body) > 1<<20 && utf8.RuneCountInString(body) > 1<<20 {
			return errors.New("单行、单段或单页超过 1,048,576 字符")
		}
		if len(location) > 1<<20 {
			return errors.New("文档定位信息过长")
		}
		normalized, err := normalizeUnit(body)
		if err != nil {
			return err
		}
		units = append(units, unit{location, body})
		terms = append(terms, indexed(normalized))
		length += len(body) + len(location) + 4
		if length >= targetBlockBytes || len(units) == 256 {
			return flush()
		}
		return nil
	})
	if writeErr != nil {
		return "", writeErr
	}
	state, message := "ready", warning
	if err != nil {
		state, message = "error", err.Error()
		if blocks != 0 {
			if _, e := tx.Exec("DELETE FROM blocks WHERE file_id=?", id); e != nil {
				return "", e
			}
		}
	} else {
		if len(units) > 0 {
			if err = flush(); err != nil {
				return "", err
			}
		}
		if blocks == 0 {
			state = "empty"
			if message == "" {
				message = "无可提取文字"
			}
		} else if warning != "" {
			state = "partial"
		}
	}
	_, err = tx.Exec("UPDATE files SET state=?,message=? WHERE id=?", state, message, id)
	return state, err
}

// ConfigureSQLiteTemp runs once before concurrent database access.
func ConfigureSQLiteTemp(db *sql.DB, path string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	dir := strings.ReplaceAll(filepath.Dir(path), "'", "''")
	_, err := db.Exec("PRAGMA temp_store_directory = '" + dir + "'")
	return err
}
