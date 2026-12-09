package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeGen(t *testing.T, root, pkg, src string) {
	t.Helper()
	dir := filepath.Join(root, pkg)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "zz_gen.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCompareTrees(t *testing.T) {
	oldDir, newDir := t.TempDir(), t.TempDir()

	writeGen(t, oldDir, "same/v1", "package v1\n\nfunc (x *A) B() *string {\n}\n")
	writeGen(t, newDir, "same/v1", "package v1\n\nfunc (x *A) B() *string {\n}\n")

	writeGen(t, oldDir, "api/v1", "package v1\n\nfunc (x *A) Items() []Item {\n}\n\nfunc (x *A) Kept() *int {\n}\n")
	writeGen(t, newDir, "api/v1", "package v1\n\nfunc (x *A) Kept() *int {\n}\n\nfunc (x *A) Item() *Item {\n}\n")

	writeGen(t, oldDir, "docs/v1", "package v1\n\n// SV: Gammal\nfunc (x *A) B() *string {\n}\n")
	writeGen(t, newDir, "docs/v1", "package v1\n\n// SV: Ny\nfunc (x *A) B() *string {\n}\n")

	writeGen(t, oldDir, "gone/v1", "package v1\n")
	writeGen(t, newDir, "gone/v2", "package v2\n")

	changes, err := compareTrees(oldDir, newDir)
	if err != nil {
		t.Fatal(err)
	}

	var pkgs []string
	for _, c := range changes {
		pkgs = append(pkgs, c.Pkg)
	}
	if want := []string{"trv/api/v1", "trv/docs/v1", "trv/gone/v1", "trv/gone/v2"}; !slices.Equal(pkgs, want) {
		t.Fatalf("changed packages = %v, want %v", pkgs, want)
	}

	api := changes[0]
	if !slices.Equal(api.Removed, []string{"func (x *A) Items() []Item"}) ||
		!slices.Equal(api.Added, []string{"func (x *A) Item() *Item"}) ||
		api.DocsChanged || !api.breaking() {
		t.Errorf("api change = %+v", api)
	}
	if docs := changes[1]; !docs.DocsChanged || docs.breaking() || len(docs.Added) != 0 {
		t.Errorf("docs change = %+v", docs)
	}
	if !changes[2].Gone || !changes[3].New {
		t.Errorf("gone/new = %+v, %+v", changes[2], changes[3])
	}

	wantRemoved := []string{"trv/api/v1: func (x *A) Items() []Item", "trv/gone/v1: whole package"}
	if got := removedAPI(changes); !slices.Equal(got, wantRemoved) {
		t.Errorf("removedAPI = %v, want %v", got, wantRemoved)
	}

	md := summaryMarkdown(changes)
	for _, want := range []string{
		"4 package(s) changed, 2 of them with breaking changes.",
		"### `trv/api/v1` (breaking)",
		"Removed:\n\n- `(x *A) Items() []Item`",
		"Added:\n\n- `(x *A) Item() *Item`",
		"### `trv/docs/v1`\n\nDocumentation updated.",
		"**Package removed.**",
		"New package.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("summary is missing %q:\n%s", want, md)
		}
	}
}

func TestSummaryMarkdownNoChanges(t *testing.T) {
	if got := summaryMarkdown(nil); got != "No changes to the public packages.\n" {
		t.Errorf("got %q", got)
	}
}
