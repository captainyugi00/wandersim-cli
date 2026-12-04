package wandersim

import (
	"encoding/json"
	"fmt"
	"io/fs"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// CatalogueFile is the embedded model catalogue, relative to the asset
// root: prices, context windows and tags as wandersim.lol/models lists
// them. It is data, not a fixture: GET /models decides which of its
// models the account sees, and every mode prices usage with it.
const CatalogueFile = "models.json"

// LoadCatalogue reads the model catalogue from fsys.
func LoadCatalogue(fsys fs.FS) ([]domain.Model, error) {
	raw, err := fs.ReadFile(fsys, CatalogueFile)
	if err != nil {
		return nil, fmt.Errorf("wandersim: %w", err)
	}
	var c struct {
		Models []domain.Model `json:"models"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("wandersim: %s: %w", CatalogueFile, err)
	}
	return c.Models, nil
}
