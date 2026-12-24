package schema

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/validation"
)

// The texts of Huma are for a programmer. Each of these follows the name of a field, such as "title must have at least 3
// characters".
func init() {
	huma.ErrorFormatter = message
	for text, own := range map[*string]string{
		&validation.MsgUnexpectedProperty:             "is not a known field",
		&validation.MsgExpectedRequiredProperty:       "must have the field %s",
		&validation.MsgExpectedRFC3339DateTime:        "must be a date with a time, such as 2035-01-31T12:00:00Z",
		&validation.MsgExpectedRFC3339Date:            "must be a date, such as 2035-01-31",
		&validation.MsgExpectedRFC3339Time:            "must be a time, such as 12:00:00",
		&validation.MsgExpectedDuration:               "must be a duration, such as 10m",
		&validation.MsgExpectedRFC5322Email:           "must be an e-mail address",
		&validation.MsgExpectedRFC5322EmailBare:       "must be an e-mail address",
		&validation.MsgExpectedRFC5890Hostname:        "must be a host name",
		&validation.MsgExpectedRFC2673IPv4:            "must be an IPv4 address",
		&validation.MsgExpectedRFC2373IPv6:            "must be an IPv6 address",
		&validation.MsgExpectedRFCIPAddr:              "must be an IP address",
		&validation.MsgExpectedRFC3986URI:             "must be a URL",
		&validation.MsgExpectedRFC3986AbsoluteURI:     "must be a complete URL, such as https://example.com",
		&validation.MsgExpectedRFC4122UUID:            "must be a UUID",
		&validation.MsgExpectedRegexp:                 "must be a regular expression",
		&validation.MsgExpectedBase64String:           "must be base64",
		&validation.MsgExpectedBoolean:                "must be true or false",
		&validation.MsgExpectedNumber:                 "must be a number",
		&validation.MsgExpectedInteger:                "must be a whole number",
		&validation.MsgExpectedString:                 "must be a text",
		&validation.MsgExpectedArray:                  "must be a list",
		&validation.MsgExpectedObject:                 "must be an object",
		&validation.MsgExpectedOneOf:                  "must be one of %s",
		&validation.MsgExpectedMinimumNumber:          "must be at least %v",
		&validation.MsgExpectedMaximumNumber:          "must be at most %v",
		&validation.MsgExpectedExclusiveMinimumNumber: "must be above %v",
		&validation.MsgExpectedExclusiveMaximumNumber: "must be below %v",
		&validation.MsgExpectedNumberBeMultipleOf:     "must be a multiple of %v",
		&validation.MsgExpectedMinLength:              "must have at least %d characters",
		&validation.MsgExpectedMaxLength:              "must have at most %d characters",
		&validation.MsgExpectedBePattern:              "must be %s",
		&validation.MsgExpectedMatchPattern:           "must match the pattern %s",
		&validation.MsgExpectedMinItems:               "must have at least %d items",
		&validation.MsgExpectedMaxItems:               "must have at most %d items",
		&validation.MsgExpectedArrayItemsUnique:       "must not have an item two times",
	} {
		*text = own
	}
}

var singular = strings.NewReplacer(" 1 characters", " 1 character", " 1 items", " 1 item")

func message(format string, args ...any) string {
	for i, arg := range args {
		switch v := arg.(type) {
		case error:
			return format // the error can contain the value
		case float64:
			args[i] = strconv.FormatFloat(v, 'f', -1, 64) // and not 5e+09
		}
	}
	return singular.Replace(fmt.Sprintf(format, args...))
}
