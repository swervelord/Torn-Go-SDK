package torn

import (
	"context"

	"github.com/swervelord/Torn-Go-SDK/compat"
)

// SelectionAlias is an old selection name that Torn renamed. Its helpers (for
// example FactionDirtbombs, RawFactionDirtbombs and the
// FactionSelections.Dirtbombs token) request Target, so code written against
// the old name keeps working. The aliases come from
// spec/routing-overrides.json.
type SelectionAlias struct {
	Resource string `json:"resource"`
	Name     string `json:"name"`
	Target   string `json:"target"`
	// Since is the Torn API version that renamed the selection.
	Since string `json:"since"`
}

// SelectionAliases lists the renamed selections that still have helpers
// under their old names.
func SelectionAliases() []SelectionAlias {
	return append([]SelectionAlias(nil), selectionAliasCatalog...)
}

// CapabilityHelperCount is the number of capability-selection helpers: one
// per routing selection plus one per selection alias.
func CapabilityHelperCount() int { return len(selectionCatalog) + len(selectionAliasCatalog) }

// Detailed requests the company profile as the detailed compatibility model
// (see Client.CompanyDetailed).
func (r CompanyAPI) Detailed(ctx context.Context, o CompanyOptions, opts ...RequestOptions) (compat.CompanyDetailedBundle, ExecutionReport, error) {
	options, err := singleOptions(opts)
	if err != nil {
		return compat.CompanyDetailedBundle{}, ExecutionReport{}, err
	}
	return r.c.CompanyDetailed(ctx, o.Params(), options)
}

// Stock requests torn/stocks for one stock (o.StockId or o.ID; see
// Client.TornStock).
func (r TornAPI) Stock(ctx context.Context, o TornOptions, opts ...RequestOptions) (compat.TornStockBundle, ExecutionReport, error) {
	options, err := singleOptions(opts)
	if err != nil {
		return compat.TornStockBundle{}, ExecutionReport{}, err
	}
	if o.StockId != nil && o.ID == nil {
		o.ID = *o.StockId
	}
	return r.c.TornStock(ctx, o.Params(), options)
}
