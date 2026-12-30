package refresh

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"agenttricks/internal/ratings"
)

type listing struct{ provider, route, id string }

func (p priceRow) listing() listing {
	provider, _ := p["provider"].(string)
	route, _ := p["route"].(string)
	id, _ := p["id"].(string)
	return listing{provider, cmp.Or(route, provider), id}
}

func sortListings(rows []priceRow) {
	slices.SortFunc(rows, func(a, b priceRow) int {
		x, y := a.listing(), b.listing()
		return cmp.Or(cmp.Compare(x.provider, y.provider), cmp.Compare(x.route, y.route), cmp.Compare(x.id, y.id))
	})
}

// Preserve listings that appeared and disappeared between ax releases.
// Keep the source numbers and dates. A relisted ID always uses its new row.
func retainHistory(active []priceRow, previous []byte, date string) ([]priceRow, error) {
	decoder := json.NewDecoder(bytes.NewReader(previous))
	decoder.UseNumber()
	var history []priceRow
	if err := decoder.Decode(&history); err != nil {
		return nil, fmt.Errorf("read previous prices: %w", err)
	}
	current := make(map[listing]bool, len(active))
	for _, p := range active {
		current[p.listing()] = true
	}
	for _, p := range history {
		asOf, _ := p["as_of"].(string)
		if asOf > date {
			return nil, fmt.Errorf("replacement prices predate the existing snapshot")
		}
		if !current[p.listing()] && p != nil {
			p["archived"] = true
			active = append(active, p)
		}
	}
	sortListings(active)
	return active, nil
}

func savePrices(path string, active []priceRow, date string) error {
	previous, err := readLocal(path)
	if errors.Is(err, os.ErrNotExist) {
		return writeRows(path, active, ratings.ReadPrices, nil)
	}
	if err != nil {
		return err
	}
	rows, err := retainHistory(active, previous, date)
	if err != nil {
		return err
	}
	return writeRows(path, rows, ratings.ReadPrices, unchanged(path, previous))
}

func unchanged(path string, previous []byte) func() error {
	return func() error {
		current, err := readLocal(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(previous, current) {
			return fmt.Errorf("%s changed during refresh, retry with the current dataset", path)
		}
		return nil
	}
}
