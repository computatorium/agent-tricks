package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"agenttricks/internal/catalog"
	"agenttricks/internal/dirs"
	"agenttricks/internal/failure"
	"agenttricks/internal/notify"
	"agenttricks/internal/planning"
	"agenttricks/internal/ratings"
	"agenttricks/internal/settings"
)

func (a app) usesInventory() bool {
	return a.cfg.Inventory.Endpoint != "" || a.cfg.Inventory.Account != "" || a.o.has("endpoint") || a.o.has("account")
}
func (a app) inventory() (catalog.InventorySource, string, error) {
	o := a.o
	defaults := a.cfg.Inventory
	src := catalog.InventorySource{Endpoint: o.get("endpoint", defaults.Endpoint), Account: o.get("account", defaults.Account), Provider: o.get("provider", a.cfg.Provider), Route: o.get("route", defaults.Route), Format: o.get("api", defaults.Format)}
	if src.Endpoint == "" || src.Account == "" {
		return src, "", failure.New("cannot read a model inventory", "no endpoint and account are set").Misuse().WithHint("--endpoint URL --account SCOPE, or the settings inventory.endpoint and inventory.account")
	}
	dir, err := dirs.Cache()
	return src, dir, err
}
func (a app) inventoryModels() ([]catalog.Model, error) {
	if !a.usesInventory() {
		return planning.Models(catalog.InventorySource{})
	}
	src, _, err := a.inventory()
	if err != nil {
		return nil, err
	}
	return planning.Models(src)
}

func (a app) models(ctx context.Context) error {
	a.staleNotice(ctx)
	w := a.o.words
	switch w[0] {
	case "matrix":
		if len(w) != 1 {
			return a.showUsage("models")
		}
		return a.modelsMatrix()
	case "alias":
		if len(w) != 3 {
			return a.showUsage("models")
		}
		return settings.WriteContext(ctx, a.dir, a.o.get("profile", ""), "alias."+w[1], w[2], a.o.has("user"))
	case "refresh", "list":
		if len(w) != 1 {
			return a.showUsage("models")
		}
		if w[0] == "list" && !a.usesInventory() {
			return a.listPublishedModels()
		}
		return a.inventoryCommand(ctx, w[0])
	}
	return a.showUsage("models")
}

func (a app) modelsMatrix() error {
	format, err := parseMatrixFormat(a.o.get("format", string(matrixText)))
	if err != nil {
		return err
	}
	asJSON := a.o.has("json") || format == matrixJSON
	if a.o.has("profile") || a.o.has("host") || a.o.has("explain") {
		return a.profileMatrix(asJSON)
	}
	models, err := ratings.ResolutionModels("")
	if err != nil {
		return err
	}
	if asJSON {
		return a.writeJSON(catalog.MatrixData(a.o.has("ids"), models))
	}
	if format == matrixMarkdown {
		a.printer().Text(catalog.MatrixMarkdown(a.o.has("ids"), models))
	} else {
		a.printer().Text(catalog.Matrix(a.o.has("ids"), models))
	}
	return nil
}

// profileMatrix shows what each role resolves to under the current settings.
func (a app) profileMatrix(asJSON bool) error {
	models, err := a.inventoryModels()
	if err != nil {
		return err
	}
	table := catalog.MatrixTable{Columns: []string{"Role", "Route", "Model", "Effort", "Model basis", "Effort basis"}}
	for _, role := range catalog.Roles() {
		v, e := catalog.Resolve(role, a.cfg.RoleOptions(role, models))
		if e != nil {
			return e
		}
		table.Rows = append(table.Rows, []string{role, v.Route, v.ID, v.Effort, v.DefaultBasis, v.EffortBasis})
	}
	if asJSON {
		return a.writeJSON(table)
	}
	a.printer().Table(table.Columns, table.Rows)
	return a.printer().Err()
}

// listPublishedModels lists the public catalog for one route.
func (a app) listPublishedModels() error {
	route := a.o.get("route", a.o.get("provider", a.cfg.Provider))
	models, err := ratings.PublishedModels(route)
	if err != nil {
		return err
	}
	if len(models) == 0 {
		return failure.New(fmt.Sprintf("cannot list models for %q", route), "ax has no published models on that route").WithHint("ax models refresh --endpoint URL --account SCOPE fetches the route's own list")
	}
	if a.o.has("json") {
		return a.writeJSON(catalog.Inventory{Source: catalog.InventorySource{Provider: route, Route: route}, Models: models})
	}
	printer := a.printer()
	for _, m := range models {
		printer.Print(m.ID)
	}
	return printer.Err()
}

// inventoryCommand refreshes the cached inventory of an endpoint or lists it.
func (a app) inventoryCommand(ctx context.Context, word string) error {
	src, dir, err := a.inventory()
	if err != nil {
		return err
	}
	var inv catalog.Inventory
	if word == "refresh" {
		token, err := a.inventoryToken()
		if err != nil {
			return err
		}
		inv, err = catalog.Refresh(ctx, dir, src, token)
		if err != nil {
			return err
		}
	} else if inv, err = catalog.Load(dir, src); err != nil {
		return err
	}
	if a.o.has("json") {
		return a.writeJSON(inv)
	}
	if word == "list" {
		for _, m := range inv.Models {
			a.printer().Print(m.ID)
		}
	} else {
		a.printer().Print(len(inv.Models), "models cached for", src.Account)
	}
	return nil
}

// inventoryToken reads the token named by --token-env, which is sent only to
// an endpoint given on the same command line.
func (a app) inventoryToken() (string, error) {
	if !a.o.has("token-env") {
		return "", nil
	}
	if !a.o.has("endpoint") {
		return "", failure.New("cannot use --token-env", "a token is sent only to an endpoint named on the same command line").Misuse().WithHint("--endpoint URL --token-env NAME")
	}
	name := a.o.get("token-env", "")
	token := os.Getenv(name)
	if token == "" {
		return "", failure.New("cannot read the inventory token", "the variable "+name+" is empty or unset").WithHint("export %s=TOKEN", name)
	}
	return token, nil
}

// staleNotice warns, on standard error and as the data-stale notification,
// when the model data is older than models.stale_after.
func (a app) staleNotice(ctx context.Context) {
	note := ratings.StaleNotice(time.Now(), a.cfg.OptionDuration("models.stale_after"))
	if note == "" {
		return
	}
	a.logPrinter().Note(note)
	if a.env != nil {
		// The line above already told the user; the notification is extra.
		_ = a.env.notify(ctx, notify.Message{Event: notify.EventDataStale, Title: "ax model data is stale", Body: note, Group: "ax-data-stale"})
	}
}
