// Package funcname finds the name of a bound method.
package funcname

import (
	"reflect"
	"regexp"
	"runtime"
	"strings"
)

// Of turns the method "app/services.(*ProjectService).Share-fm" into "services.ProjectService.Share".
func Of(fn any) string {
	name := runtime.FuncForPC(reflect.ValueOf(fn).Pointer()).Name()
	name = name[strings.LastIndex(name, "/")+1:]
	return strings.NewReplacer("(*", "", ")", "", "-fm", "").Replace(name)
}

var anonymous = regexp.MustCompile(`\.(func)?\d+(\.|$)`)

// Stable reports whether the name stays equal when a person adds a different function.
func Stable(name string) bool { return !anonymous.MatchString(name) }
