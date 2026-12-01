// Package quirks detects MTAs whose milter implementation needs workarounds.
package quirks

import (
	"regexp"
	"strconv"
	"strings"
)

var sendmailVersionRe = regexp.MustCompile(`^8\.\d+\.\d+\b`)

// IsSendmail reports whether mtaVersion (the value of the {v} macro) looks like a Sendmail version number.
func IsSendmail(mtaVersion string) bool {
	return sendmailVersionRe.MatchString(mtaVersion)
}

// IsStalwart reports whether daemonName (the value of the {daemon_name} macro) belongs to the Stalwart mail server.
// Stalwart sends "Stalwart v<version>" as {daemon_name} with every connect command.
func IsStalwart(daemonName string) bool {
	return strings.HasPrefix(daemonName, "Stalwart v")
}

var stalwartVersionRe = regexp.MustCompile(`^Stalwart v(\d+)\.(\d+)\.(\d+)`)

// IsStalwartBefore reports whether daemonName belongs to a Stalwart mail server with a version older than
// major.minor.patch. A Stalwart daemon name without a version we can parse counts as old, so that we rather apply
// a workaround that is not needed (anymore) than miss one.
func IsStalwartBefore(daemonName string, major, minor, patch int) bool {
	if !IsStalwart(daemonName) {
		return false
	}
	m := stalwartVersionRe.FindStringSubmatch(daemonName)
	if m == nil {
		return true
	}
	want := [3]int{major, minor, patch}
	for i, s := range m[1:] {
		v, err := strconv.Atoi(s)
		if err != nil {
			return true
		}
		if v != want[i] {
			return v < want[i]
		}
	}
	return false
}

// StalwartLegacyHeaders reports whether daemonName belongs to a Stalwart version before v1.1.0.
// These versions put every SMFIR_ADDHEADER (and SMFIR_INSHEADER with a header name that is not in the message yet)
// at the top, ignore SMFIR_CHGHEADER with index 0 and write header values as-is (no "\n" to "\r\n" conversion).
// Stalwart v1.1.0 applies header edits like libmilter.
func StalwartLegacyHeaders(daemonName string) bool {
	return IsStalwartBefore(daemonName, 1, 1, 0)
}

// StalwartSkipsEOBWithNoBody reports whether daemonName belongs to a Stalwart version before v1.1.1.
// These versions do not send the end of the message when SMFIP_NOBODY was negotiated.
func StalwartSkipsEOBWithNoBody(daemonName string) bool {
	return IsStalwartBefore(daemonName, 1, 1, 1)
}
