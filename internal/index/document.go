package index

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wlyzqm/SuSearch/internal/filetype"
)

type Passage struct {
	Location string `json:"location"`
	Text     string `json:"text"`
}

type DocumentPage struct {
	FileID     int64     `json:"file_id"`
	Path       string    `json:"path"`
	State      string    `json:"state"`
	Passages   []Passage `json:"passages"`
	NextCursor string    `json:"next_cursor"`
}

var (
	ErrDocumentUnavailable = errors.New("文件未索引、已变更或类型已禁用，请重新搜索")
	errCursor              = errors.New("文档游标无效或已过期，请重新搜索")
)

// Use the exact FTS row ID (block ID and row index) plus a UTF-8 byte
// offset. Replaced blocks get new IDs, so old cursors cannot silently skip
// ahead to a newer version of a document.
func documentCursor(rowID int64, offset int) string {
	return strconv.FormatInt(rowID, 10) + ":" + strconv.Itoa(offset)
}

func parseCursor(cursor string) (int64, int, error) {
	if cursor == "" {
		return 0, 0, nil
	}
	if len(cursor) > 27 { // 19 digits for an int64, a colon and up to 7 offset digits.
		return 0, 0, errCursor
	}
	a, b, _ := strings.Cut(cursor, ":")
	rowID, err := strconv.ParseInt(a, 10, 64)
	offset, offErr := strconv.Atoi(b)
	if err != nil || rowID < 256 || offErr != nil || offset < 0 || offset >= maxBlockBytes || documentCursor(rowID, offset) != cursor {
		return 0, 0, errCursor
	}
	return rowID, offset, nil
}

// Copy only the requested UTF-8 prefix, even for a multi-megabyte source row.
func passageText(data []byte, maxChars int) (string, int) {
	end, count := 0, 0
	for end < len(data) && count < maxChars {
		_, size := utf8.DecodeRune(data[end:])
		end += size
		count++
	}
	return string(data[:end]), count
}

// ReadDocument reads a single snapshot of the index, never the original file.
func ReadDocument(ctx context.Context, db *sql.DB, fileID int64, cursor string, limit int, enabled filetype.Selection) (DocumentPage, error) {
	if fileID <= 0 {
		return DocumentPage{}, ErrDocumentUnavailable
	}
	if limit == 0 {
		limit = 20
	}
	if limit < 1 || limit > 20 {
		return DocumentPage{}, errors.New("每页可读取 1–20 段正文")
	}
	rowID, offset, err := parseCursor(cursor)
	if err != nil {
		return DocumentPage{}, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return DocumentPage{}, err
	}
	defer tx.Rollback()
	page := DocumentPage{FileID: fileID, Passages: make([]Passage, 0, limit)}
	var ext string
	err = tx.QueryRowContext(ctx, "SELECT path,ext,state FROM files WHERE id=?", fileID).Scan(&page.Path, &ext, &page.State)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !enabled.Enabled(ext) {
		return DocumentPage{}, ErrDocumentUnavailable
	}
	if err != nil {
		return DocumentPage{}, err
	}
	if page.State != "ready" && page.State != "partial" {
		if cursor != "" {
			return DocumentPage{}, errCursor
		}
		return page, nil
	}

	// Each block contains at least one passage. One extra block suffices to
	// tell whether a page ending on a block boundary has a successor.
	rows, err := tx.QueryContext(ctx, "SELECT id,payload FROM blocks WHERE file_id=? AND id>=? ORDER BY id LIMIT ?", fileID, rowID>>8, limit+1)
	if err != nil {
		return DocumentPage{}, err
	}
	defer rows.Close()
	var decoder blockDecoder
	left := 8000
	for rows.Next() {
		var id int64
		var blob sql.RawBytes
		if err := rows.Scan(&id, &blob); err != nil {
			return DocumentPage{}, err
		}
		if rowID != 0 && rowID>>8 != id {
			return DocumentPage{}, errCursor
		}
		if left == 0 || len(page.Passages) == limit {
			page.NextCursor = documentCursor(id<<8, 0)
			return page, nil
		}
		units, err := decoder.decode(blob)
		if err != nil {
			return DocumentPage{}, err
		}
		i := int(rowID & 255)
		if i >= len(units) {
			return DocumentPage{}, errCursor
		}
		rowID = 0
		for ; i < len(units); i++ {
			pos := id<<8 | int64(i)
			body := units[i][1]
			if offset >= len(body) || !utf8.RuneStart(body[offset]) {
				return DocumentPage{}, errCursor
			}
			location, _ := passageText(units[i][0], 256)
			text, count := passageText(body[offset:], left)
			page.Passages = append(page.Passages, Passage{Location: location, Text: text})
			left -= count
			if offset+len(text) < len(body) {
				page.NextCursor = documentCursor(pos, offset+len(text))
				return page, nil
			}
			if i+1 < len(units) && (left == 0 || len(page.Passages) == limit) {
				page.NextCursor = documentCursor(pos+1, 0)
				return page, nil
			}
			offset = 0
		}
	}
	if err := rows.Err(); err != nil {
		return DocumentPage{}, err
	}
	if rowID != 0 {
		return DocumentPage{}, errCursor
	}
	return page, nil
}
