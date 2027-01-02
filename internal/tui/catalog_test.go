package tui

import (
	"testing"

	"github.com/frostyard/firn/internal/catalog"
	"github.com/frostyard/firn/internal/recipe"
)

func TestFormatCatalogOption(t *testing.T) {
	e := CatalogEntry{Family: recipe.FamilyBootc, Name: "snow", Description: "My custom desktop", Ref: "registry.example/desk:latest"}
	if got, want := formatCatalogOption(e), "snow — My custom desktop"; got != want {
		t.Errorf("formatCatalogOption = %q, want %q", got, want)
	}
}

func TestLoadCatalogIsTheSharedCatalog(t *testing.T) {
	got, gotWarn := LoadCatalog()
	want, wantWarn := catalog.Load()
	if len(got) != len(want) || (gotWarn == nil) != (wantWarn == nil) {
		t.Fatalf("LoadCatalog = %d entries (warn %v), catalog.Load = %d (warn %v)", len(got), gotWarn, len(want), wantWarn)
	}
}
