// guardrailctl operates an existing server exclusively through HTTP.
package ctlcmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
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
func run(args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "mcp-proxy" {
		return runMCPProxy(args[1:], os.Stdin, out, os.Stderr)
	}
	if len(args) > 0 && args[0] == "run" {
		return runRun(args, out)
	}
	if len(args) > 0 && args[0] == "audit" {
		return runAudit(args, out)
	}
	if len(args) > 0 && args[0] == "binding" {
		return runBinding(args, out)
	}
	if len(args) > 0 && args[0] == "scene" {
		return runScene(args, out)
	}
	flags := flag.NewFlagSet("guardrailctl", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.Usage = func() {
		fmt.Fprintln(out, "Usage: guardrailctl [--server URL] status|version|capabilities\n       guardrailctl scene apply --help\n       guardrailctl binding list|put|delete --help\n       guardrailctl audit list|export --help\n       guardrailctl run create|get|wait|report|revision|submission|list|submit|rotate-credential --help\n       guardrailctl mcp-proxy --config POLICY.yaml [--server URL] [--run-dir DIR] -- <downstream-cmd> [args...]")
		flags.PrintDefaults()
	}
	server := flags.String("server", defaultServerURL(), "OpenGuardrail service URL")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return usageError("invalid flags")
	}
	if flags.NArg() != 1 {
		return usageError("usage: guardrailctl [--server URL] status|version|capabilities")
	}
	command := flags.Arg(0)
	if command != "status" && command != "version" && command != "capabilities" {
		return usageError("supported commands: status, version, capabilities")
	}
	token := os.Getenv("OPEN_GUARDRAIL_TOKEN")
	client, err := newAPIClient(*server, token, 5*time.Second, diagnosticResponseLimit, false)
	if err != nil {
		return err
	}
	ctx := context.Background()
	var result response
	switch command {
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
	if err = validateResponse(result, diagnosticResponseLimit, command+" request", false); err != nil {
		return err
	}
	_, err = out.Write(result.GetBody())
	return err
}
