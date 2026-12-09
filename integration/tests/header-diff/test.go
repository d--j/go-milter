package main

import (
	"context"
	"io"
	"log"

	"github.com/d--j/go-milter/integration"
	"github.com/d--j/go-milter/mailfilter"
)

// The same as the header tests, but without trx.HeadersEnforceOrder: the header changes get sent as
// SMFIR_CHGHEADER and SMFIR_INSHEADER at specific positions (header.Diff).
//
// The runner compares the output of Sendmail with integration.CompareOutputSendmail, which ignores the header
// order: Sendmail counts header entries it does not send to the milter for the SMFIR_INSHEADER index, so the
// insert positions only get checked with the other MTAs.
func main() {
	integration.Test(func(ctx context.Context, trx mailfilter.Trx) (mailfilter.Decision, error) {
		switch trx.MailFrom().Addr {
		case "add-first@example.com":
			f := trx.Headers().Fields()
			f.Next()
			f.InsertBefore("X-First1", "Test")
			f.InsertBefore("X-First2", "Test")
		case "add-middle@example.com":
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "Subject" {
					f.InsertBefore("X-Middle1", "Test")
					f.InsertBefore("X-Middle2", "Test")
					break
				}
			}
		case "around-from@example.com":
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "From" {
					f.InsertBefore("X-Before", "Test")
					f.InsertAfter("X-After", "Test")
					break
				}
			}
		case "after-deleted@example.com":
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "To" {
					f.InsertAfter("X-After-To", "Test")
					f.Del()
					break
				}
			}
		case "del-empty@example.com":
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "X-Empty" {
					f.Del()
				}
			}
		case "multi@example.com":
			f := trx.Headers().Fields()
			first := true
			for f.Next() {
				if first {
					f.InsertBefore("X-First1", "Test")
					f.InsertBefore("X-First2", "Test")
					first = false
				}
				if f.CanonicalKey() == "Subject" {
					f.Del()
				}
				if f.CanonicalKey() == "Date" {
					f.InsertBefore("X-Before-DATE", "Test")
				}
			}
			trx.Headers().Add("X-ADD1", "Test")
		default:
			return mailfilter.CustomErrorResponse(500, "unknown mail from"), nil
		}
		b, _ := io.ReadAll(trx.Headers().Reader())
		log.Printf("from %s header %q", trx.MailFrom().Addr, string(b))
		return mailfilter.Accept, nil
	})
}
