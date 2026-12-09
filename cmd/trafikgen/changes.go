package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// pkgChange describes how one generated public package changed.
type pkgChange struct {
	Pkg            string // e.g. trv/trainannouncement/v1dot9
	New, Gone      bool   // the whole package was added or removed
	Added, Removed []string
	DocsChanged    bool // documentation comments changed
	OtherChanged   bool // the file changed in a way not covered above
}

func (c pkgChange) breaking() bool {
	return c.Gone || len(c.Removed) > 0
}

// compareTrees compares the generated public packages under oldDir and
// newDir. Only packages that changed are returned, sorted by path.
func compareTrees(oldDir, newDir string) ([]pkgChange, error) {
	oldFiles, err := genFiles(oldDir)
	if err != nil {
		return nil, err
	}
	newFiles, err := genFiles(newDir)
	if err != nil {
		return nil, err
	}

	var rels []string
	for rel := range oldFiles {
		rels = append(rels, rel)
	}
	for rel := range newFiles {
		if _, ok := oldFiles[rel]; !ok {
			rels = append(rels, rel)
		}
	}
	slices.Sort(rels)

	var changes []pkgChange
	for _, rel := range rels {
		c := pkgChange{Pkg: filepath.ToSlash(filepath.Join("trv", filepath.Dir(rel)))}
		oldSrc, inOld := oldFiles[rel]
		newSrc, inNew := newFiles[rel]
		switch {
		case !inOld:
			c.New = true
		case !inNew:
			c.Gone = true
		case bytes.Equal(oldSrc, newSrc):
			continue
		default:
			oldFuncs, newFuncs := funcLines(oldSrc), funcLines(newSrc)
			c.Removed = missing(oldFuncs, newFuncs)
			c.Added = missing(newFuncs, oldFuncs)
			c.DocsChanged = !sameSet(commentLines(oldSrc), commentLines(newSrc))
			c.OtherChanged = len(c.Added) == 0 && len(c.Removed) == 0 && !c.DocsChanged
		}
		changes = append(changes, c)
	}
	return changes, nil
}

// genFiles reads every zz_gen.go under dir, keyed by path relative to dir.
func genFiles(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "zz_gen.go" {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = src
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return files, nil
	}
	return files, err
}

// funcLines returns the signatures of the top-level functions in a gofmt'd
// file, which all start a line with "func ".
func funcLines(src []byte) []string {
	return matchingLines(src, func(line string) (string, bool) {
		if !strings.HasPrefix(line, "func ") {
			return "", false
		}
		return strings.TrimSuffix(line, " {"), true
	})
}

func commentLines(src []byte) []string {
	return matchingLines(src, func(line string) (string, bool) {
		line = strings.TrimSpace(line)
		return line, strings.HasPrefix(line, "//")
	})
}

func matchingLines(src []byte, match func(string) (string, bool)) []string {
	var res []string
	sc := bufio.NewScanner(bytes.NewReader(src))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if s, ok := match(sc.Text()); ok {
			res = append(res, s)
		}
	}
	return res
}

// missing returns the entries of a that are not in b, in a's order.
func missing(a, b []string) []string {
	var res []string
	for _, s := range a {
		if !slices.Contains(b, s) {
			res = append(res, s)
		}
	}
	return res
}

func sameSet(a, b []string) bool {
	return len(missing(a, b)) == 0 && len(missing(b, a)) == 0
}

// removedAPI flattens the breaking parts of changes into one line each.
func removedAPI(changes []pkgChange) []string {
	var res []string
	for _, c := range changes {
		if c.Gone {
			res = append(res, c.Pkg+": whole package")
		}
		for _, f := range c.Removed {
			res = append(res, c.Pkg+": "+f)
		}
	}
	return res
}

// summaryMarkdown renders changes for a pull request or release notes.
func summaryMarkdown(changes []pkgChange) string {
	if len(changes) == 0 {
		return "No changes to the public packages.\n"
	}

	var b strings.Builder
	breaking := 0
	for _, c := range changes {
		if c.breaking() {
			breaking++
		}
	}
	fmt.Fprintf(&b, "%d package(s) changed", len(changes))
	if breaking > 0 {
		fmt.Fprintf(&b, ", %d of them with breaking changes", breaking)
	}
	b.WriteString(".\n")

	for _, c := range changes {
		fmt.Fprintf(&b, "\n### `%s`", c.Pkg)
		if c.breaking() {
			b.WriteString(" (breaking)")
		}
		b.WriteString("\n\n")
		switch {
		case c.New:
			b.WriteString("New package.\n")
			continue
		case c.Gone:
			b.WriteString("**Package removed.**\n")
			continue
		}
		writeFuncList(&b, "Removed", c.Removed)
		writeFuncList(&b, "Added", c.Added)
		if c.DocsChanged {
			b.WriteString("Documentation updated.\n")
		}
		if c.OtherChanged {
			b.WriteString("Generated code changed without any change to the API or its documentation.\n")
		}
	}
	return b.String()
}

func writeFuncList(b *strings.Builder, title string, funcs []string) {
	if len(funcs) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n\n", title)
	for _, f := range funcs {
		fmt.Fprintf(b, "- `%s`\n", strings.TrimPrefix(f, "func "))
	}
	b.WriteString("\n")
}
