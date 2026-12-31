package cert

import (
	"fmt"
	"strings"
)

// ParseARN returns the region and account of an ACM certificate ARN.
func ParseARN(arn string) (region, account string, err error) {
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) != 6 || parts[0] != "arn" || parts[2] != "acm" || parts[3] == "" || parts[4] == "" ||
		!strings.HasPrefix(parts[5], "certificate/") {
		return "", "", fmt.Errorf("%q isn't an ACM certificate ARN (arn:aws:acm:<region>:<account>:certificate/<id>)", arn)
	}
	return parts[3], parts[4], nil
}
