package main

import (
	"context"
	"io"
	"log"
	"log/slog"
	"os"

	"github.com/altshift/terraform-provider-gws/internal/provider"
	"github.com/altshiftab/utils_go/pkg/cli/argument_parser"
	"github.com/altshiftab/utils_go/pkg/cli/argument_parser/option"
	"github.com/altshiftab/utils_go/pkg/http/types/http_context_extractor"
	"github.com/altshiftab/utils_go/pkg/http/types/http_context_extractor/http_context_extractor_config"
	altshiftHttpLogger "github.com/altshiftab/utils_go/pkg/log/http_logger"
	"github.com/altshiftab/utils_go/pkg/log/http_logger/http_logger_config"
	altshiftOauth2 "github.com/altshiftab/utils_go/pkg/oauth2"
	"github.com/altshiftab/utils_go/pkg/schema"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
)

var version = "dev"

// address is the source consumers name the provider by, and what a debug session's reattach
// configuration is keyed on.
const address = "app.terraform.io/altshift/gws"

// newHttpContextExtractor describes the provider's HTTP requests to the log with every credential
// they carry masked. Terraform writes what the provider logs at debug level into its own log, and
// the provider's requests carry credentials in their bodies: the OAuth token exchanges, the
// delegation assertion IAM's signJwt answers with, and a user's password on create and update. The
// masks apply to every URL, since a request's URL is no promise of what its body holds.
func newHttpContextExtractor() *http_context_extractor.Extractor {
	everyUrl := &schema.Url{}

	return http_context_extractor.New(
		http_context_extractor_config.WithReplaceableMessages(http_logger_config.DefaultReplaceableMessages...),
		http_context_extractor_config.WithMaskedUrlParams(&schema.Url{Query: "access_token&id_token&key"}),
		http_context_extractor_config.WithMaskedRequestBodyFields(&http_context_extractor_config.MaskedBodyFields{
			Url:    everyUrl,
			Fields: append(altshiftOauth2.TokenRequestCredentialFields(), altshiftOauth2.TokenResponseCredentialFields()...),
		}),
		http_context_extractor_config.WithMaskedResponseBodyFields(&http_context_extractor_config.MaskedBodyFields{
			Url:    everyUrl,
			Fields: append(altshiftOauth2.TokenResponseCredentialFields(), "signedJwt"),
		}),
	)
}

// newLogger logs at debug level to writer, which Terraform reads the provider's log from on stderr.
func newLogger(writer io.Writer) *slog.Logger {
	return altshiftHttpLogger.New(
		http_logger_config.WithLogLevel(slog.LevelDebug),
		http_logger_config.WithWriter(writer),
		http_logger_config.WithHttpContextExtractor(newHttpContextExtractor()),
	).Logger
}

func newParser(debug *bool) *argument_parser.Parser {
	return &argument_parser.Parser{
		Description: "Terraform provider for Google Workspace. Terraform starts it; it is not run by hand.",
		Options: []option.Option{
			option.NewBoolOption(0, "debug", "Run the provider with support for debuggers like delve.", false, debug),
		},
	}
}

func main() {
	var debug bool

	parser := newParser(&debug)
	if err := parser.Validate(); err != nil {
		log.Fatal(err.Error())
	}
	parser.ParseOrExit()

	slog.SetDefault(newLogger(os.Stderr))

	opts := providerserver.ServeOpts{
		Address: address,
		Debug:   debug,
	}

	err := providerserver.Serve(context.Background(), provider.New(version), opts)
	if err != nil {
		log.Fatal(err.Error())
	}
}
