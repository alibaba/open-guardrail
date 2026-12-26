// guardrailctl operates an existing server exclusively through HTTP.
package ctlcmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
)

const diagnosticResponseLimit = 1 << 20

// Main runs the command using process arguments and standard streams.
func Main() {
	if err := runNormalized(os.Args[1:], os.Stdout); err != nil {
		var pluginErr *pluginExitError
		if errors.As(err, &pluginErr) {
			os.Exit(pluginErr.code)
		}
		if jsonRequested(os.Args[1:]) {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"kind": "guardrail.error/v1", "schemaVersion": "guardrail.error/v1", "code": commandExitCode(err), "message": err.Error(), "retryable": commandExitCode(err) == exitConnection})
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(commandExitCode(err))
	}
}

func jsonRequested(args []string) bool {
	for i := 0; i < len(args); i++ {
		if (args[i] == "--format" || args[i] == "-format" || args[i] == "-f") && i+1 < len(args) && args[i+1] == "json" {
			return true
		}
		if args[i] == "--format=json" || args[i] == "-format=json" || args[i] == "-f=json" {
			return true
		}
	}
	return false
}

func addDiagnostics(root *cobra.Command, transport *publicCoreTransport) {
	workspace := &cobra.Command{Use: "workspace", RunE: func(*cobra.Command, []string) error { return usageError("usage: guardrailctl workspace list") }}
	root.AddCommand(workspace)
	for _, name := range []string{"status", "version", "capabilities", "workspace list"} {
		cmd := &cobra.Command{Use: name, Args: cobra.NoArgs}
		if name == "workspace list" {
			cmd.Use = "list"
			workspace.AddCommand(cmd)
		} else {
			root.AddCommand(cmd)
		}
		cmd.RunE = func(cmd *cobra.Command, _ []string) error {

			client, err := newAPIClient(transport.server, transport.token, 5*time.Second, diagnosticResponseLimit, false)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var result response
			switch name {
			case "workspace list":
				result, err = client.generated.ListWorkspacesWithResponse(ctx)
			case "status":
				result, err = client.generated.GetReadinessWithResponse(ctx)
			case "version":
				result, err = client.generated.GetVersionWithResponse(ctx)
			case "capabilities":
				result, err = client.generated.GetCapabilitiesWithResponse(ctx)
			}
			if err != nil {
				return transportError(err, false)
			}
			if err = validateResponse(result, diagnosticResponseLimit, name+" request", false); err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(result.GetBody())
			return err
		}

	}
}
