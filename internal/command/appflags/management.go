package appflags

import (
	"time"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/management"
)

// ManagementFlags holds connection settings for the REST resource API, not the ping API.
type ManagementFlags struct {
	// URL is the deployment URL, including its optional route prefix.
	URL *tinyflags.Secret
	// Token authenticates resource requests.
	Token *tinyflags.Secret
	// Timeout bounds each management request.
	Timeout *time.Duration
	// AllowInsecureHTTP enables explicitly trusted remote HTTP connections.
	AllowInsecureHTTP *bool
	// userAgent identifies the calling build.
	userAgent string
}

// RegisterManagement registers settings shared by management subcommands.
func RegisterManagement(command *tinyflags.Command, userAgent string) ManagementFlags {
	command.HideEnvs()
	command.Note("\nFlags can also be set using ECHOCTL__<FLAG_NAME> environment variables; for example ECHOCTL__API_URL.")

	flags := ManagementFlags{
		userAgent: userAgent,
		URL: command.Secret("api-url", tinyflags.Secret{}, "Echo deployment URL, including any route prefix").
			Section(sectionConnection).
			Placeholder("URL").
			Required().
			NotBlank().
			Value(),
		Token: command.Secret("api-token", tinyflags.Secret{}, "Echo management API bearer token").
			Section(sectionConnection).
			Placeholder("SECRET").
			Required().
			Value(),
		Timeout: command.Duration("api-timeout", 15*time.Second, "Timeout per resource API request").
			Section(sectionConnection).
			Validate(tinyflags.Positive[time.Duration]()).
			Value(),
		AllowInsecureHTTP: command.Bool("allow-insecure-http", false, "Allow HTTP connections to non-loopback hosts").
			Section(sectionConnection).
			Value(),
	}

	command.Validate(flags.validate)
	return flags
}

// validate checks connection settings before running a management command.
func (f ManagementFlags) validate() error {
	_, err := f.Client()
	return err
}

// Client creates the management transport from parsed flags.
func (f ManagementFlags) Client() (*management.Client, error) {
	return management.New(f.URL.Reveal(), f.Token.Reveal(), f.userAgent, *f.Timeout, *f.AllowInsecureHTTP)
}

// RegisterManifest adds the required local desired configuration file.
func RegisterManifest(command *tinyflags.Command) *string {
	return command.String("file", "", "Desired resource manifest (YAML or JSON)").
		Placeholder("FILE").
		Required().
		NotBlank().
		Value()
}

// RegisterState adds the state file used for stable resource identities.
func RegisterState(command *tinyflags.Command) *string {
	return command.String("state", ".echoctl-state.json", "Local resource identity state file").
		Placeholder("FILE").
		NotBlank().
		Value()
}
