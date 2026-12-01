package mailfilter

import (
	"time"

	"github.com/d--j/go-milter"
)

type options struct {
	decisionAt      DecisionAt
	errorHandling   ErrorHandling
	body            *bodyOption
	header          *headerOption
	rcptToValidator RcptToValidator
	onPanicCallback milter.PanicCallback
	deferDiscard    bool
	readTimeout     *time.Duration
	maxSessions     *int
}

type Option func(opt *options)

// DecisionAt defines when the filter decision is made.
type DecisionAt int

const (
	// The DecisionAtConnect constant makes the mail filter call the decision function after the connected event.
	DecisionAtConnect DecisionAt = iota

	// The DecisionAtHelo constant makes the mail filter call the decision function after the HELO/EHLO event.
	DecisionAtHelo

	// The DecisionAtMailFrom constant makes the mail filter call the decision function after the MAIL FROM event.
	DecisionAtMailFrom

	// The DecisionAtData constant makes the mail filter call the decision function after the DATA event (all RCPT TO were sent).
	DecisionAtData

	// The DecisionAtEndOfHeaders constant makes the mail filter call the decision function after the EOH event (all headers were sent).
	DecisionAtEndOfHeaders

	// The DecisionAtEndOfMessage constant makes the mail filter call the decision function at the end of the SMTP transaction.
	// This is the default.
	DecisionAtEndOfMessage
)

// WithDecisionAt sets the decision point for the [MailFilter].
// The default is [DecisionAtEndOfMessage].
// If your decision function also made modifications to the Trx (e.g., added a recipient),
// the Mailfilter will automatically delay sending your decision to the MTA
// until [milter.Milter.EndOfMessage] gets called (after the DATA command finished).
func WithDecisionAt(decisionAt DecisionAt) Option {
	return func(opt *options) {
		opt.decisionAt = decisionAt
	}
}

type ErrorHandling int

const (
	// Error just throws the error. The connection to the MTA will break, and the MTA will decide what happens to the SMTP transaction.
	Error ErrorHandling = iota
	// AcceptWhenError accepts the transaction despite the error (it gets logged).
	AcceptWhenError
	// TempFailWhenError temporarily rejects the transaction (and logs the error).
	TempFailWhenError
	// RejectWhenError rejects the transaction (and logs the error).
	RejectWhenError
)

// WithErrorHandling sets the error handling for the [MailFilter].
// The default is [TempFailWhenError].
func WithErrorHandling(errorHandling ErrorHandling) Option {
	return func(opt *options) {
		opt.errorHandling = errorHandling
	}
}

type MaxAction int

const (
	// RejectMessageWhenTooBig rejects the message with "552 5.3.4 Maximum allowed body size of %d bytes exceeded." or
	// "552 5.3.4 Maximum allowed header lines (%d) exceeded."
	RejectMessageWhenTooBig MaxAction = iota
	// ClearWhenTooBig will allow the message to pass, but Trx.Body or Trx.Headers will be empty.
	ClearWhenTooBig
	// TruncateWhenTooBig will allow the message to pass,
	// but Trx.Body will be truncated to only the first maxSize bytes
	// or Trx.Headers will be truncated to only the first maxHeaders headers.
	TruncateWhenTooBig
)

type headerOption struct {
	Max       uint32
	MaxAction MaxAction
}

// WithHeader sets the maximum number of headers the [MailFilter] will collect.
// If the number of headers is bigger than maxHeaders, the milter will use maxAction to determine what happens.
//
// If you do not call this function, the default values are:
//   - maxHeaders: 512
//   - maxAction: TruncateWhenTooBig
func WithHeader(maxHeaders uint32, maxAction MaxAction) Option {
	return func(opt *options) {
		opt.header = &headerOption{Max: maxHeaders, MaxAction: maxAction}
	}
}

type bodyOption struct {
	Skip      bool
	MaxMem    int
	MaxSize   int64
	MaxAction MaxAction
}

// WithoutBody configures the [MailFilter] to not request and collect the mail body.
// Use this option when you do not need Trx.Body or Trx.Data in your decision function.
func WithoutBody() Option {
	return func(opt *options) {
		opt.body = &bodyOption{Skip: true}
	}
}

// WithBody configures the [MailFilter] body collection.
// When the message body is bigger than maxMem bytes, the body will be written to a temporary file.
// Otherwise, it will be kept in memory.
// If maxSize is bigger than 0, the milter will stop collecting the body after maxSize bytes
// and use maxAction to determine what happens.
//
// If you do not call this function, the default values are:
//   - maxMem: 200 KiB
//   - maxSize: 100 MiB
//   - maxAction: TruncateWhenTooBig
func WithBody(maxMem int, maxSize int64, maxAction MaxAction) Option {
	return func(opt *options) {
		opt.body = &bodyOption{MaxMem: maxMem, MaxSize: maxSize, MaxAction: maxAction}
	}
}

// WithRcptToValidator set a custom validator function that can be used to reject individual RCPT TO addresses.
// If you do not set this, all recipient addresses will be accepted.
// Your decision function can, of course, always remove recipients from the transaction (without notifying the SMTP client).
// The validator runs at the RCPT TO stage, so [New] returns an error when you combine it with [WithDecisionAt]
// set to [DecisionAtConnect], [DecisionAtHelo] or [DecisionAtMailFrom].
func WithRcptToValidator(validator RcptToValidator) Option {
	return func(opt *options) {
		opt.rcptToValidator = validator
	}
}

// WithOnPanic sets a custom callback function that receives panics that the mailfilter or its milter backend caught.
// If you do not set this, panics get logged with [milter.LogWarning].
func WithOnPanic(callback milter.PanicCallback) Option {
	return func(opt *options) {
		opt.onPanicCallback = callback
	}
}

// WithStalwartDeferredDiscard makes the mail filter send a [Discard] decision that was made before the DATA command
// (e.g. with [DecisionAtMailFrom] or by a [RcptToValidator]) only at the end of the message when the MTA is Stalwart.
//
// Stalwart (checked with v1.0.3 and v1.2.2) answers a discard at MAIL FROM with "250" and ends the SMTP transaction,
// so the SMTP client gets a "503" for its next RCPT TO or DATA command. At RCPT TO it only removes this recipient.
// Sendmail and Postfix accept the rest of the transaction and silently drop the message.
// With this option you get the Sendmail/Postfix behavior with Stalwart.
//
// Only use this option when the milter runs at Stalwart's data stage (this is the default for new milters in
// Stalwart). Stalwart opens a new milter connection for each stage it runs the milter on, and only the data stage
// connection sees the end of the message. When the milter only runs at e.g. the mail stage, the deferred
// Discard never gets sent, and Stalwart delivers the message.
//
// This option has no effect for other MTAs.
func WithStalwartDeferredDiscard() Option {
	return func(opt *options) {
		opt.deferDiscard = true
	}
}

// WithReadTimeout sets how long the mail filter waits for the next command of the MTA before it closes the session.
// The default is [milter.DefaultServerReadTimeout] (1 hour and 5 minutes).
// The MTA sends commands while the SMTP client talks to it, so do not set this lower than the time your MTA waits
// for the next SMTP command (Sendmail: 1 hour, Postfix: 5 minutes by default).
// A timeout of 0 disables the read-timeout.
// See [milter.WithReadTimeout].
func WithReadTimeout(timeout time.Duration) Option {
	return func(opt *options) {
		opt.readTimeout = &timeout
	}
}

// WithMaxSessions sets the maximum number of concurrent MTA connections the mail filter handles.
// When the limit is reached, the mail filter accepts new connections only after a session ended.
// The default is [milter.DefaultServerMaxSessions] (1000). A value smaller than 1 removes the limit.
// See [milter.WithMaxSessions].
func WithMaxSessions(maxSessions int) Option {
	return func(opt *options) {
		opt.maxSessions = &maxSessions
	}
}
