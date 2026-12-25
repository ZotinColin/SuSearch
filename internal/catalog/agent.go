package catalog

import (
	"context"

	"github.com/wlyzqm/SuSearch/internal/filetype"
	"github.com/wlyzqm/SuSearch/internal/index"
)

// EnabledTypes follows the latest selection, even while a scan is pending.
func (s *Service) EnabledTypes() filetype.Selection {
	return filetype.Selection(s.requested.Load())
}

func (s *Service) ReadDocument(ctx context.Context, fileID int64, cursor string, limit int) (index.DocumentPage, error) {
	page, err := index.ReadDocument(ctx, s.db, fileID, cursor, limit, s.EnabledTypes())
	// The user may have disabled this type while we waited for the database.
	if err == nil && !s.EnabledTypes().Enabled(filetype.Ext(page.Path)) {
		return index.DocumentPage{}, index.ErrDocumentUnavailable
	}
	return page, err
}
