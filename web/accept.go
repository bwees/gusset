package web

import (
	"mime"
	"slices"
	"strconv"
	"strings"
)

// accepted returns the first of names that a header such as Accept or Accept-Encoding permits, or an empty text. List a name
// before its patterns, because "text/html;q=0, */*" does not permit HTML.
func accepted(header []string, names ...string) string {
	weights := map[string]float64{}
	for entry := range strings.SplitSeq(strings.Join(header, ","), ",") {
		name, options, _ := strings.Cut(entry, ";")
		weight := 1.0
		if _, params, err := mime.ParseMediaType("a/b;" + options); err == nil && params["q"] != "" {
			weight, _ = strconv.ParseFloat(params["q"], 64)
		}
		weights[strings.ToLower(strings.TrimSpace(name))] = weight
	}
	i := slices.IndexFunc(names, func(name string) bool { _, sent := weights[name]; return sent })
	if i < 0 || weights[names[i]] == 0 {
		return ""
	}
	return names[i]
}
