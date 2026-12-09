package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/phille97/trafikinfo/internal/meta"
	"github.com/phille97/trafikinfo/internal/tree"
	"github.com/phille97/trafikinfo/internal/xsd"
)

func generate(_ context.Context, dir string, output string) error {
	schemas := []string{}

	if err := filepath.WalkDir(dir, func(path string, info fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && filepath.Ext(path) == ".xsd" {
			schemas = append(schemas, path)
		}
		return nil
	}); err != nil {
		return err
	}

	if len(schemas) == 0 {
		return fmt.Errorf("no .xsd files found in %s", dir)
	}

	for _, schema := range schemas {
		if err := generateOne(schema, output); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(schema), err)
		}
	}

	return nil
}

func generateOne(schema, output string) (err error) {
	// The tree walker panics on XSD constructs it doesn't understand.
	// Turn that into an error that names the schema.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("unsupported schema: %v", r)
		}
	}()

	mdata := meta.ParseSchema(schema)

	r, err := os.Open(schema)
	if err != nil {
		return err
	}
	data, err := parse(r, mdata)
	r.Close()
	if err != nil {
		return err
	}

	fmt.Println("walking XSD for ", mdata.Name, mdata.Version)
	render := tree.WalkXSD(data)

	pkgDir := filepath.Join(strings.ToLower(mdata.Name), mdata.PackageVersion())

	fmt.Println("rendering internal for", mdata.Name, mdata.Version)
	var internal bytes.Buffer
	render.InternalTemplate(&internal)
	if err := writeGoFile(filepath.Join(output, "internal", "trv", pkgDir, "zz_gen.go"), internal.Bytes()); err != nil {
		return err
	}

	fmt.Println("rendering public for", mdata.Name, mdata.Version)
	var public bytes.Buffer
	render.PublicTemplate(&public)
	if err := writeGoFile(filepath.Join(output, "trv", pkgDir, "zz_gen.go"), public.Bytes()); err != nil {
		return err
	}

	return nil
}

// writeGoFile gofmts src and writes it to path. Formatting also parses the
// code, so a template that renders invalid Go fails here.
func writeGoFile(path string, src []byte) error {
	formatted, err := format.Source(src)
	if err != nil {
		return fmt.Errorf("generated invalid Go for %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, formatted, 0o644)
}

func parse(r io.Reader, meta meta.Data) (*xsd.Schema, error) {
	schema := xsd.Schema{
		Meta: meta,
	}
	dec := xml.NewDecoder(r)

	if err := dec.Decode(&schema); err != nil {
		return nil, err
	}
	return &schema, nil
}
