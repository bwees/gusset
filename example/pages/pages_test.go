package pages_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	docs     = "../../docs/docs"
	builders = "../../contributing" // the pages for the work on gusset
	tutorial = "getting-started.md"
	gap      = "// ..."
)

var (
	block = regexp.MustCompile("(?ms)^```go([^\n]*)\n(.*?)^```")
	name  = regexp.MustCompile(`(title|source)="([^"]+)"`)
	link  = regexp.MustCompile(`\]\(([^):#\s]+)(?:#[^)]*)?\)`) // to a file, and not to an address
)

// pages calls visit for each page below the paths.
func pages(t *testing.T, visit func(path, page string), below ...string) {
	t.Helper()
	for _, start := range below {
		err := filepath.WalkDir(start, func(path string, _ os.DirEntry, err error) error {
			if err != nil || filepath.Ext(path) != ".md" {
				return err
			}
			page, err := os.ReadFile(path)
			visit(path, string(page))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestTheCodeOfThePages compares each Go block that has a file name with this file. A title is a file of the example
// application, and a source is a file of this folder. A block can leave lines out. Each other block must be correct Go.
func TestTheCodeOfThePages(t *testing.T) {
	blocks := 0
	pages(t, func(path, page string) {
		for _, at := range block.FindAllStringSubmatchIndex(page, -1) {
			blocks++
			line := 1 + strings.Count(page[:at[0]], "\n")
			code, file := page[at[4]:at[5]], name.FindStringSubmatch(page[at[2]:at[3]])
			if file == nil {
				if !parses(code) {
					t.Errorf("%s:%d is not correct Go", path, line)
				}
				continue
			}
			folder := "../todo"
			if file[1] == "source" {
				folder = "."
			} else if filepath.Base(path) == tutorial {
				folder = "../notes"
			}
			source, err := os.ReadFile(filepath.Join(folder, file[2]))
			if err != nil {
				t.Errorf("%s:%d: %v", path, line, err)
			} else if missing := firstMissing(code, string(source)); missing != "" {
				t.Errorf("%s:%d: %s does not have this line at this place: %s", path, line, file[2], missing)
			}
		}
	}, docs, builders)
	if blocks == 0 {
		t.Error("no page has code")
	}
}

// TestTheLinksOutsideTheSite finds the file of each link. The build of the site checks the other pages.
func TestTheLinksOutsideTheSite(t *testing.T) {
	links := 0
	pages(t, func(path, page string) {
		for _, found := range link.FindAllStringSubmatch(page, -1) {
			links++
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), found[1])); err != nil {
				t.Errorf("%s: %v", path, err)
			}
		}
	}, builders, filepath.Join(module, "README.md"))
	if links == 0 {
		t.Error("no page has a link")
	}
}

// firstMissing is the first line of code that is not in source after the lines before it. Space does not count.
func firstMissing(code, source string) string {
	lines := strings.Split(source, "\n")
	for wanted := range strings.Lines(code) {
		if text := squeeze(wanted); text != "" && text != gap {
			for len(lines) > 0 && squeeze(lines[0]) != text {
				lines = lines[1:]
			}
			if len(lines) == 0 {
				return text
			}
			lines = lines[1:]
		}
	}
	return ""
}

func squeeze(line string) string { return strings.Join(strings.Fields(line), " ") }

// parses accepts a file, declarations, statements, or the fields of a struct or of a literal.
func parses(code string) bool {
	for _, wrapped := range []string{
		code, "package p\n" + code, "package p\nfunc _() {\n" + code + "}",
		"package p\ntype _ struct {\n" + code + "}", "package p\nvar _ = T{\n" + code + "}",
	} {
		if _, err := parser.ParseFile(token.NewFileSet(), "", wrapped, 0); err == nil {
			return true
		}
	}
	return false
}
