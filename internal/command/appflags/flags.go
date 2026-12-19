// Package appflags registers shared reporting and execution flags.
package appflags

import (
	"errors"
	"time"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echo/pkg/client"
	"github.com/containeroo/echo/pkg/protocol"
)

const (
	// sectionConnection groups signal connection settings in help output.
	sectionConnection = "Connection"
	// sectionRetry groups retry budget settings in help output.
	sectionRetry = "Retries"
	// SectionExecution groups execution reporting settings in help output.
	SectionExecution = "Execution"
)

// ReportingFlags holds parsed settings for a signal-scoped reporting client.
type ReportingFlags struct {
	// PingURL identifies the signal's base ping endpoint.
	PingURL *tinyflags.Secret
	// PingToken optionally authenticates reports to the signal.
	PingToken *tinyflags.Secret
	// RequestTimeout bounds each request independently.
	RequestTimeout *time.Duration
	// MaxRetries limits additional attempts per report.
	MaxRetries *int
	// RetryInitialDelay sets the initial backoff ceiling.
	RetryInitialDelay *time.Duration
	// RetryMaxDelay caps the exponential backoff.
	RetryMaxDelay *time.Duration
	// ReportTimeout bounds all attempts and waits.
	ReportTimeout *time.Duration
	// AllowInsecureHTTP permits HTTP to non-loopback hosts.
	AllowInsecureHTTP *bool
	// userAgent identifies the build and is not a user-facing flag.
	userAgent string
}

// RegisterReporting adds the connection settings shared by all reporting commands.
func RegisterReporting(command *tinyflags.Command, userAgent string) ReportingFlags {
	command.HideEnvs()
	command.Note("\nFlags can also be set using ECHOCTL__<FLAG_NAME> environment variables; for example ECHOCTL__PING_URL.")

	flags := ReportingFlags{
		userAgent: userAgent,
		PingURL: command.Secret("ping-url", tinyflags.Secret{}, "Signal ping URL, including /ping/<id>").
			Section(sectionConnection).
			Placeholder("URL").
			Required().
			NotBlank().
			Value(),
		PingToken: command.Secret("ping-token", tinyflags.Secret{}, "Optional signal bearer token (32–256 URL-safe ASCII characters)").
			Section(sectionConnection).
			Placeholder("SECRET").
			Value(),
		RequestTimeout: command.Duration("request-timeout", client.DefaultRequestTimeout, "Timeout for each reporting attempt").
			Section(sectionConnection).
			Placeholder("DURATION").
			Validate(tinyflags.Positive[time.Duration]()).
			Value(),
		MaxRetries: command.Int("max-retries", client.DefaultMaxRetries, "Maximum additional attempts per report (0 disables retries)").
			Section(sectionRetry).
			Validate(tinyflags.NonNegative[int]()).
			Value(),
		RetryInitialDelay: command.Duration("retry-initial-delay", client.DefaultRetryInitialDelay, "Initial exponential backoff ceiling before jitter").
			Section(sectionRetry).
			Validate(tinyflags.Positive[time.Duration]()).
			Value(),
		RetryMaxDelay: command.Duration("retry-max-delay", client.DefaultRetryMaxDelay, "Maximum local backoff (Retry-After may be longer)").
			Section(sectionRetry).
			Validate(tinyflags.Positive[time.Duration]()).
			Value(),
		ReportTimeout: command.Duration("report-timeout", client.DefaultReportTimeout, "Total timeout including attempts and retry delays").
			Section(sectionRetry).
			Validate(tinyflags.Positive[time.Duration]()).
			Value(),
		AllowInsecureHTTP: command.Bool("allow-insecure-http", false, "Allow HTTP connections to non-loopback hosts").
			Section(sectionConnection).
			Value(),
	}

	command.Validate(flags.validate)
	return flags
}

// validate checks all SDK settings without sending a report.
func (f ReportingFlags) validate() error {
	_, err := f.Client()
	return err
}

// clientOptions translates parsed transport flags into client options.
func (f ReportingFlags) clientOptions() []client.Option {
	opts := []client.Option{
		client.WithRequestTimeout(*f.RequestTimeout),
		client.WithMaxRetries(*f.MaxRetries),
		client.WithRetryInitialDelay(*f.RetryInitialDelay),
		client.WithRetryMaxDelay(*f.RetryMaxDelay),
		client.WithReportTimeout(*f.ReportTimeout),
		client.WithUserAgent(f.userAgent),
	}
	if *f.AllowInsecureHTTP {
		opts = append(opts, client.WithAllowInsecureHTTP())
	}
	return opts
}

// Client constructs a reporting client after command parsing.
func (f ReportingFlags) Client() (*client.Client, error) {
	return client.New(f.PingURL.Reveal(), f.PingToken.Reveal(), f.clientOptions()...)
}

// RegisterRunID registers a correlation identifier with the command's requiredness policy.
func RegisterRunID(command *tinyflags.Command, required bool) *string {
	flag := command.String("run-id", "", "Execution UUID (use the same ID for start and completion)").
		Section(SectionExecution).
		Placeholder("UUID")
	if required {
		flag.Required()
	}

	return flag.Validate(func(id string) error {
		if !required && id == "" {
			return nil
		}
		if !protocol.ValidRunID(id) {
			return errors.New("run-id requires a valid execution UUID")
		}
		return nil
	}).Value()
}

// RegisterMessage adds a bounded plain-text reporting message.
func RegisterMessage(command *tinyflags.Command, description string) *string {
	return command.String("message", "", description).
		Section(SectionExecution).
		Validate(protocol.ValidateMessage).
		Value()
}
