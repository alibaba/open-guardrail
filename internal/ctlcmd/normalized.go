package ctlcmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const rootHelp = `guardrailctl is the core CLI for OpenGuardrail — evidence-based action guardrails for AI agents, CI/CD, and operators.

Use "guardrailctl <command> --help" for command syntax, examples, and safety guidance.
Add "--format json" for structured output and structured help.

Usage:
  guardrailctl [command]

Core Commands:
  audit        Query and export redacted audit events [+]
  binding      Manage exact resource bindings for a Scene [+]
  policy       Inspect and manage Policy drafts and immutable Revisions [+]
  run          Create, inspect, wait, and submit evaluation Runs [+]
  scene        Inspect and initialize Scenes [+]
  workspace    List registered workspaces and their projects [+]

Utility Commands:
  capabilities Inspect server capabilities and API compatibility
  status       Check OpenGuardrail server readiness
  version      Print server version information

Global Flags:
  -f, --format string   output format: table, plain, json (default "table")
  -h, --help            help for guardrailctl
  -p, --project string  optional project ID (or GUARDRAIL_PROJECT)
  -q, --quiet           only output essential identifiers (e.g. runId, policyId)
      --server string   OpenGuardrail service origin (or OPEN_GUARDRAIL_URL / local runtime.json)
      --verbose         show request timings, resolved endpoint, and local diagnostics
  -v, --version         query the server version
      --client-version  print local client version offline (use alone)
  -w, --workspace string optional workspace ID (or GUARDRAIL_WORKSPACE)

Use "guardrailctl [command] --help" for more information about a command.
  [+] marks commands with subcommands.
  External plugins in PATH named "guardrailctl-<name>" can be invoked as "guardrailctl <name>".`

func runNormalized(args []string, out io.Writer) error {
	var buffer bytes.Buffer
	transport := &publicCoreTransport{token: os.Getenv("OPEN_GUARDRAIL_TOKEN")}
	root := publicRoot(transport, &buffer)
	flags := root.PersistentFlags()
	flags.StringVar(&transport.server, "server", "", "service origin")
	flags.StringVarP(&transport.workspace, "workspace", "w", os.Getenv("GUARDRAIL_WORKSPACE"), "workspace ID")
	flags.StringVarP(&transport.project, "project", "p", os.Getenv("GUARDRAIL_PROJECT"), "project ID")
	format := flags.StringP("format", "f", "table", "output format: table, plain, json")
	quiet := flags.BoolP("quiet", "q", false, "only output identifiers")
	verbose := flags.Bool("verbose", false, "show endpoint and timings")
	help := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == root {
			fmt.Fprintln(&buffer, rootHelp)
			return
		}
		help(cmd, args)
	})
	// Accept historical single-dash long options without touching downstream arguments.
	original := args
	args = append([]string{}, args...)
	if len(args) > 0 && (args[0] == "-v" || args[0] == "--version") {
		args[0] = "version"
	}
	for i, arg := range args {
		if arg == "--" {
			break
		}
		name, _, _ := strings.Cut(arg, "=")
		switch name {
		case "-format", "-server", "-workspace", "-project", "-event-type", "-actor-id", "-resource-type", "-resource-id", "-from", "-to", "-limit", "-cursor", "-output":
			args[i] = "-" + arg
		}
	}
	// Only parse the prefix here. Plugins and the proxy own their remaining arguments.
	flags.SetInterspersed(false)
	flags.SetOutput(io.Discard)
	if err := flags.Parse(args); err != nil && !errors.Is(err, pflag.ErrHelp) {
		return usageError(err.Error())
	} else if err == nil {
		args = flags.Args()
		if flags.ArgsLenAtDash() >= 0 {
			return usageError("expected a command before --")
		}
		if len(args) > 0 {
			tail := original[len(original)-len(args)+1:]
			if handled, err := transport.dispatchExternal(root, args[0], tail, *format, out); handled {
				return err
			}
		}
	}
	started := time.Now()
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if flags.Changed("server") && transport.server == "" {
			return usageError("--server requires a URL")
		}
		if transport.server == "" {
			transport.server = defaultServerURL()
		}
		if *format != "table" && *format != "plain" && *format != "json" {
			return usageError("--format must be table, plain or json")
		}
		switch cmd.CommandPath() {
		case "guardrailctl status", "guardrailctl version", "guardrailctl capabilities", "guardrailctl workspace list":
			return nil
		}
		origin, err := parseServer(transport.server)
		if err != nil {
			return usageError(err.Error())
		}
		if origin.Path != "" {
			return usageError("server must be an origin without a path")
		}
		return nil
	}
	root.SetArgs(append([]string{}, args...))
	err := root.Execute()
	if *verbose {
		fmt.Fprintf(os.Stderr, "server=%s elapsed=%s\n", transport.server, time.Since(started).Round(time.Millisecond))
	}
	if err != nil {
		var commandErr *commandError
		if errors.As(err, &commandErr) {
			return err
		}
		return usageError(err.Error())
	}
	if bytes.Contains(buffer.Bytes(), []byte("Usage:")) && !json.Valid(buffer.Bytes()) {
		if *format == "json" {
			return json.NewEncoder(out).Encode(map[string]string{"help": strings.TrimSpace(buffer.String())})
		}
		_, err := io.Copy(out, &buffer)
		return err
	}
	return RenderOutput(buffer.Bytes(), *format, *quiet, out)
}

type pluginExitError struct{ code int }

func (e *pluginExitError) Error() string { return "plugin exited" }

func (t *publicCoreTransport) dispatchExternal(root *cobra.Command, name string, args []string, format string, out io.Writer) (bool, error) {
	if name == "mcp-proxy" {
		if t.server != "" {
			args = append([]string{"--server", t.server}, args...)
		}
		return true, runMCPProxy(args, os.Stdin, out, os.Stderr)
	}
	if _, _, err := root.Find([]string{name}); err == nil || name == "help" || name == "completion" {
		return false, nil
	}
	explicit := t.server != "" || os.Getenv("OPEN_GUARDRAIL_URL") != ""
	if t.server == "" {
		t.server = defaultServerURL()
	}
	handled, code := RunExternalPlugin("guardrailctl", name, args, map[string]string{
		"GUARDRAIL_SERVER_URL": t.server, "GUARDRAIL_WORKSPACE": t.workspace,
		"GUARDRAIL_PROJECT": t.project, "GUARDRAIL_FORMAT": format,
		"GUARDRAIL_SERVER_EXPLICIT": strconv.FormatBool(explicit),
	}, os.Stdin, out, os.Stderr)
	if code != 0 {
		return true, &pluginExitError{code: code}
	}
	if !handled && name == "mcp" {
		return true, usageError("guardrailctl mcp requires the guardrailctl-mcp plugin; install it before retrying")
	}
	return handled, nil
}

// RenderOutput applies the shared table, plain, JSON and quiet output contract.
func RenderOutput(data []byte, format string, quiet bool, out io.Writer) error {
	if len(data) == 0 {
		return nil
	}
	var value any
	if json.Unmarshal(data, &value) != nil {
		_, err := out.Write(data)
		return err
	}
	if quiet {
		ids := extractIDs(value)
		for _, id := range ids {
			if _, err := fmt.Fprintln(out, id); err != nil {
				return err
			}
		}
		return nil
	}
	if format == "json" {
		_, err := out.Write(data)
		return err
	}
	if format == "plain" {
		pretty, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(pretty))
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			fmt.Fprintf(w, "%s\t%s\n", key, compactValue(typed[key]))
		}
	case []any:
		for _, item := range typed {
			fmt.Fprintln(w, compactValue(item))
		}
	default:
		fmt.Fprintln(w, compactValue(value))
	}
	return w.Flush()
}

func compactValue(value any) string { data, _ := json.Marshal(value); return string(data) }

func extractIDs(value any) []string {
	switch typed := value.(type) {
	case []any:
		var ids []string
		for _, item := range typed {
			ids = append(ids, extractIDs(item)...)
		}
		return ids
	case map[string]any:
		for _, key := range []string{"runId", "policyId", "revisionId", "id", "key"} {
			if id, ok := typed[key].(string); ok && id != "" {
				return []string{id}
			}
		}
		for _, key := range []string{"run", "scene", "policy", "revision", "items"} {
			if nested, ok := typed[key]; ok {
				return extractIDs(nested)
			}
		}
	}
	return nil
}
