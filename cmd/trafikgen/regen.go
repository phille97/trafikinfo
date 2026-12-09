package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// generatedTrees are the directories, relative to the module root, whose
// package subdirectories are entirely generated. Files directly inside them,
// such as trv/shared.go, are hand written and left alone.
var generatedTrees = []string{
	"trv",
	filepath.Join("internal", "trv"),
}

// regen downloads the schemas, generates the code and replaces the generated
// packages under root. Everything is built in a scratch directory first, so a
// failure at any step leaves the checked-in code untouched.
//
// If report is set, the public API the regeneration removed is written to
// that file, one entry per line; the file is empty when nothing was removed.
// If summary is set, a Markdown summary of the changes is written to it.
func regen(ctx context.Context, root, report, summary string) error {
	if _, err := os.Stat(filepath.Join(root, "trv", "shared.go")); err != nil {
		return fmt.Errorf("%s does not look like the trafikinfo module root: %w", root, err)
	}

	// Inside root rather than os.TempDir, so that the final swap is a
	// rename on the same filesystem.
	work, err := os.MkdirTemp(root, ".trafikgen-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	zips := filepath.Join(work, "zips")
	schemas := filepath.Join(work, "schemas")
	output := filepath.Join(work, "output")
	if err := os.Mkdir(zips, 0o755); err != nil {
		return err
	}

	log.Println("downloading schemas...")
	if err := download(ctx, zips); err != nil {
		return fmt.Errorf("schema download failed:\n%w", err)
	}
	if err := extract(ctx, zips, schemas); err != nil {
		return fmt.Errorf("schema extraction failed: %w", err)
	}

	log.Println("generating code...")
	if err := generate(ctx, schemas, output); err != nil {
		return fmt.Errorf("generation failed: %w", err)
	}

	changes, err := compareTrees(filepath.Join(root, "trv"), filepath.Join(output, "trv"))
	if err != nil {
		return err
	}
	removed := removedAPI(changes)

	if err := swap(root, output, filepath.Join(work, "old")); err != nil {
		return err
	}
	log.Println("generated code updated")

	if report != "" {
		var content string
		if len(removed) > 0 {
			content = strings.Join(removed, "\n") + "\n"
		}
		if err := os.WriteFile(report, []byte(content), 0o644); err != nil {
			return fmt.Errorf("writing report: %w", err)
		}
	}

	if summary != "" {
		if err := os.WriteFile(summary, []byte(summaryMarkdown(changes)), 0o644); err != nil {
			return fmt.Errorf("writing summary: %w", err)
		}
	}

	if len(removed) > 0 {
		log.Printf("WARNING: the regeneration removed public API, which breaks users of these packages:\n  %s",
			strings.Join(removed, "\n  "))
	}
	return nil
}

// swap moves the current generated packages out of root into old, and the
// new ones from output into root. If any move fails, the moves done so far
// are undone.
func swap(root, output, old string) (err error) {
	type move struct{ from, to string }
	var done []move
	defer func() {
		if err == nil {
			return
		}
		for _, m := range slices.Backward(done) {
			if rerr := os.Rename(m.to, m.from); rerr != nil {
				err = errors.Join(err, fmt.Errorf("rollback failed, restore with git checkout: %w", rerr))
				return
			}
		}
	}()
	mv := func(from, to string) error {
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
		done = append(done, move{from, to})
		return nil
	}

	for _, tree := range generatedTrees {
		pkgs, err := subdirs(filepath.Join(root, tree))
		if err != nil {
			return err
		}
		for _, p := range pkgs {
			if err := mv(filepath.Join(root, tree, p), filepath.Join(old, tree, p)); err != nil {
				return err
			}
		}
	}
	for _, tree := range generatedTrees {
		pkgs, err := subdirs(filepath.Join(output, tree))
		if err != nil {
			return err
		}
		if len(pkgs) == 0 {
			return fmt.Errorf("generation produced no packages in %s", tree)
		}
		for _, p := range pkgs {
			if err := mv(filepath.Join(output, tree, p), filepath.Join(root, tree, p)); err != nil {
				return err
			}
		}
	}
	return nil
}

func subdirs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var res []string
	for _, e := range entries {
		if e.IsDir() {
			res = append(res, e.Name())
		}
	}
	return res, nil
}
