package web

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/bwees/gusset/apperr"
)

var codeOfARow = regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| (\\d+) \\|")

// TestTheErrorCodesOfThePage compares reference/errors.md with all codes that this package can write.
func TestTheErrorCodesOfThePage(t *testing.T) {
	page, err := os.ReadFile("../website/docs/reference/errors.md")
	if err != nil {
		t.Fatal(err)
	}
	var documented []string
	for _, row := range codeOfARow.FindAllStringSubmatch(string(page), -1) {
		documented = append(documented, row[1]+" "+row[2])
	}
	known := []error{errInvalidJSON, errNoRoute, errMethod, errBodySize, errMediaType, errInternal, errTimeout, errPermissionMissing, errCrossOrigin}
	for kind := range statusByKind {
		known = append(known, &apperr.Error{Kind: kind})
	}
	var written []string
	for _, err := range known {
		p := ProblemOf(t.Context(), err)
		written = append(written, fmt.Sprint(p.Code, " ", p.Status))
	}
	slices.Sort(documented)
	slices.Sort(written)
	if !slices.Equal(documented, written) {
		t.Errorf("the page has\n%q\nthe package writes\n%q", documented, written)
	}
}
