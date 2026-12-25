package pages_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "../.."

// source calls visit for each string in the library, without the tests and the examples.
func source(t *testing.T, visit func(text string)) {
	t.Helper()
	err := filepath.WalkDir(module, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "docs" || d.Name() == "example" || d.Name() == ".scratch" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				if text, err := strconv.Unquote(l.Value); err == nil {
					visit(text)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

var (
	messageTable = regexp.MustCompile(`(?m)^\| Mistake +\| Message +\|\n\|[-| ]+\n((?:\|.*\n)+)`)
	code         = regexp.MustCompile("`([^`]+)`")
	verb         = regexp.MustCompile(`%[qsvdwT]`)
)

// TestTheMessagesOfThePages finds each message of the tables "Mistake | Message" in the source.
func TestTheMessagesOfThePages(t *testing.T) {
	var formats []*regexp.Regexp
	source(t, func(text string) {
		if len(verb.ReplaceAllString(text, "")) > 8 { // a shorter one fits everywhere
			formats = append(formats, regexp.MustCompile(`(^|: |^[A-Z_]+ )`+strings.Join(escape(verb.Split(text, -1)), `.*`)+`$`))
		}
	})
	messages := 0
	err := filepath.WalkDir(docs, func(path string, _ os.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".md" {
			return err
		}
		page, err := os.ReadFile(path)
		for _, table := range messageTable.FindAllStringSubmatch(string(page), -1) {
			for row := range strings.Lines(table[1]) {
				cells := strings.Split(row, "|")
				message := code.FindStringSubmatch(cells[len(cells)-2])
				if message == nil {
					t.Errorf("%s: no message in %s", path, row)
					continue
				}
				messages++
				if !slices.ContainsFunc(formats, func(f *regexp.Regexp) bool { return f.MatchString(message[1]) }) {
					t.Errorf("%s: no code writes %s", path, message[1])
				}
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if messages < 40 {
		t.Errorf("found only %d messages", messages)
	}
}

func escape(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = regexp.QuoteMeta(p)
	}
	return out
}
