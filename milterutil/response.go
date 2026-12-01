package milterutil

import (
	"fmt"
	"strings"

	"golang.org/x/text/transform"
)

// MaxResponseSize is the maximum size of a response string in bytes.
// It is 64 KiB - 2 bytes.
// It is unknown if all MTA implementations can handle such long responses.
// But it is the technical maximum size of a response string (One milter packet is 64KB minus 1 byte for the NUL byte and 1 byte for the command byte).
const MaxResponseSize = 64*1024*1024 - 2

// FormatResponse generates an SMTP response string.
// smtpCode must be between 100 and 599, otherwise this function returns an error.
// reason is the human-readable reason for the response (UTF-8 encoded). It can start with an RFC 2034 Enhanced Error Code.
// The response is formatted as a multi-line response when (a) the reason already contains new-lines, or (b) the lines would get longer than 950 bytes.
// "\n" line endings in reason get canonicalized to "\r\n". A NUL byte gets replaced with SP. "%" in reason gets replaced with "%%".
// This function returns an error when the resulting SMTP text has a length of more than [DataSize64K] - 1 (65534 bytes).
//
// Some examples:
//
//	FormatResponse(250, "Accept") // "250 Accept"
//	FormatResponse(250, "%") // "250 %%"
//	FormatResponse(550, "5.7.1 Command rejected") // "550 5.7.1 Command rejected"
//	FormatResponse(550, "5.7.1 Command rejected\nContact support") // "550-5.7.1 Command rejected\r\n550 5.7.1 Contact support"
//	FormatResponse(550, "Crazy\u0000") // "550 Crazy "
//
// See https://www.iana.org/assignments/smtp-enhanced-status-codes/smtp-enhanced-status-codes.xhtml for a list of extended error codes and when to use them.
func FormatResponse(smtpCode uint16, reason string) (string, error) {
	if smtpCode < 100 || smtpCode > 599 {
		return "", fmt.Errorf("milter: invalid code %d", smtpCode)
	}
	// bail early if the reason is way too long
	if len(reason) > MaxResponseSize-4 {
		return "", fmt.Errorf("milter: reason too long: %d > %d", len(reason), MaxResponseSize-4)
	}
	reason = strings.TrimRight(reason, "\r\n")
	// bail early if the formatted reason will be too long – this avoids running the transformers on huge inputs
	if minLen := minFormattedResponseLen(reason); minLen > MaxResponseSize {
		return "", fmt.Errorf("milter: formatted reason too long: at least %d > %d", minLen, MaxResponseSize)
	}
	escapeAndNormalize := transform.Chain(&NulToSpTransformer{}, &DoublePercentTransformer{}, &CrLfCanonicalizationTransformer{})
	data, _, _ := transform.String(escapeAndNormalize, reason)
	data, _, _ = transform.String(&MaximumLineLengthTransformer{}, data)
	data, _, _ = transform.String(&SMTPReplyTransformer{Code: smtpCode}, data)
	if len(data) > MaxResponseSize {
		return "", fmt.Errorf("milter: formatted reason too long: %d > %d", len(data), MaxResponseSize)
	}
	return data, nil
}

// minFormattedResponseLen returns a lower bound of the length that [FormatResponse] produces for reason.
// reason must already have its trailing line endings removed.
//
// The calculation is exact for the escaping and CR LF canonicalization and the 4 byte SMTP code prefix of each line.
// It ignores the line breaks [MaximumLineLengthTransformer] inserts and the repeated RFC 2034 enhanced error codes.
// Both only make the result longer, so the returned value never overestimates.
func minFormattedResponseLen(reason string) int {
	crLf := strings.Count(reason, "\r\n")
	cr := strings.Count(reason, "\r")
	lf := strings.Count(reason, "\n")
	// CR LF stays as-is, a lone CR or lone LF gets expanded to CR LF
	lineBreaks := cr + lf - crLf
	escapedLen := len(reason) + strings.Count(reason, "%") + (cr - crLf) + (lf - crLf)
	return escapedLen + 4*(lineBreaks+1)
}
