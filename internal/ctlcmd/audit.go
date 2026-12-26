package ctlcmd

import (
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	contract "github.com/alibaba/open-guardrail/api/openapi"
)

const auditResponseLimit = 4 << 20

func addAudit(root *cobra.Command, transport *publicCoreTransport) {
	audit := &cobra.Command{Use: "audit", Short: "Query administrator audit events", RunE: func(*cobra.Command, []string) error {
		return usageError("usage: guardrailctl audit list|export [flags]")
	}}
	root.AddCommand(audit)
	for _, name := range []string{"list", "export"} {
		cmd := &cobra.Command{Use: name, Args: cobra.NoArgs}
		audit.AddCommand(cmd)
		flags := cmd.Flags()
		event := flags.String("event-type", "", "exact event type")
		actor := flags.String("actor-id", "", "exact actor ID")
		resourceType := flags.String("resource-type", "", "exact stored resource type")
		resourceID := flags.String("resource-id", "", "exact stored resource ID")
		from := flags.String("from", "", "inclusive RFC3339 timestamp")
		to := flags.String("to", "", "exclusive RFC3339 timestamp")
		limit := flags.Int("limit", 20, "maximum events (1-100)")
		cursor := flags.String("cursor", "", "opaque cursor from the preceding page with the same filters")
		var output string
		if name == "export" {
			flags.StringVar(&output, "output", "", "new private JSON file; defaults to stdout")
		}

		cmd.RunE = func(cmd *cobra.Command, _ []string) error {
			server := transport.server
			if *limit < 1 || *limit > 100 {
				return usageError("use no positional arguments and --limit between 1 and 100")
			}
			empty := false
			cmd.Flags().Visit(func(f *pflag.Flag) {
				if root.PersistentFlags().Lookup(f.Name) == nil && f.Value.String() == "" {
					empty = true
				}
			})
			if empty {
				return usageError("explicit flag values cannot be empty")
			}
			params := &contract.ListAuditEventsParams{Limit: limit}
			if *event != "" {
				params.EventType = event
			}
			if *actor != "" {
				params.ActorId = actor
			}
			if *resourceType != "" {
				params.ResourceType = resourceType
			}
			if *resourceID != "" {
				params.ResourceId = resourceID
			}
			if *cursor != "" {
				params.Cursor = cursor
			}
			if *from != "" {
				parsed, err := parseAuditTime(*from)
				if err != nil {
					return err
				}
				params.From = &parsed
			}
			if *to != "" {
				parsed, err := parseAuditTime(*to)
				if err != nil {
					return err
				}
				params.To = &parsed
			}
			if params.From != nil && params.To != nil && *params.From >= *params.To {
				return usageError("--from must precede --to")
			}
			redacted := name == "export"
			params.Redacted = &redacted
			client, err := newCompatibleClient(server, "", auditResponseLimit)
			if err != nil {
				return err
			}
			response, err := client.generated.ListAuditEventsWithResponse(cmd.Context(), params)
			if err != nil {
				return transportError(err, false)
			}
			if err = validateResponse(response, auditResponseLimit, "Audit query", false); err != nil {
				return err
			}
			if response.StatusCode() != 200 || response.JSON200 == nil || response.JSON200.Items == nil || response.JSON200.Redacted != redacted {
				return internalError("invalid audit page response")
			}
			return writeExport(output, response.Body, cmd.OutOrStdout())
		}

	}
}
func parseAuditTime(value string) (int64, error) {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil || parsed.Unix() < 0 {
		return 0, usageError("audit times must be RFC3339 timestamps on or after the Unix epoch")
	}
	return parsed.Unix(), nil
}
