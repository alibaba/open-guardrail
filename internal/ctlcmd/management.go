package ctlcmd

import (
	"strings"

	"github.com/spf13/cobra"
)

func (c *coreCLI) addManagement(parent *cobra.Command, resource string) {
	add := func(use, method string, args cobra.PositionalArgs, suffix string) {
		command := &cobra.Command{Use: use, Args: args, RunE: func(cmd *cobra.Command, values []string) error {
			id := values[0]
			if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/:?#") {
				return c.opts.Usage("invalid resource identifier")
			}
			endpoint := "/api/v1alpha1/" + resource + "/" + segment(id) + suffix
			var body any
			switch cmd.Name() {
			case "rename":
				body = map[string]string{"name": values[1]}
			case "set-resource-admins":
				if id != "workspace" && id != "project" && id != "platform" {
					return c.opts.Usage("expected workspace, project or platform")
				}
				endpoint = "/api/v1alpha1/resource-admins/" + id
				fallthrough
			case "set-admins":
				update := map[string]any{"maintainers": values[1:]}
				if cmd.Flags().Changed("expected-maintainers") {
					previous, err := cmd.Flags().GetStringSlice("expected-maintainers")
					if err != nil {
						return err
					}
					update["expectedMaintainers"] = append([]string{}, previous...)
				}
				body = update
			case "set-default-policy":
				var expected any
				if values[2] != "-" {
					expected = values[2]
				}
				body = map[string]any{"policyId": values[1], "expectedDefaultPolicyId": expected}
			}
			raw, err := c.opts.Request(cmd.Context(), method, endpoint, body, true, "")
			if err != nil {
				return err
			}
			return c.opts.Emit(raw)
		}}
		if command.Name() == "set-admins" || command.Name() == "set-resource-admins" {
			command.Flags().StringSlice("expected-maintainers", nil, "previous direct list in GET order, comma separated (empty for none)")
		}
		parent.AddCommand(command)
	}
	add("rename <id> <name>", "PATCH", cobra.ExactArgs(2), "")
	add("set-admins <id> <operator>...", "PUT", cobra.MinimumNArgs(2), "/maintainers")
	if resource == "scenes" {
		add("set-resource-admins <level> <operator>...", "PUT", cobra.MinimumNArgs(2), "")
		add("set-default-policy <sceneKey> <policyId> <previousId-or-dash>", "PUT", cobra.ExactArgs(3), "/default-policy")
		add("delete <sceneKey>", "DELETE", cobra.ExactArgs(1), "")
	} else {
		add("archive <policyId>", "POST", cobra.ExactArgs(1), ":archive")
		add("unarchive <policyId>", "POST", cobra.ExactArgs(1), ":unarchive")
	}
}
