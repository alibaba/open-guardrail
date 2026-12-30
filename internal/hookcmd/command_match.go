package hookcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alibaba/open-guardrail/internal/localdaemon"
	"github.com/alibaba/open-guardrail/internal/pack"
	"mvdan.cc/sh/v3/syntax"
)

// Read only local matching data. Never load the Spec, start Git or contact
// the service here. A child directory cannot hide its parent's registration.
func activeCommands(o *options, cwd string) ([]commandRule, error) {
	home, err := localdaemon.Home()
	if err != nil {
		return nil, err
	}
	base := filepath.Join(home, "local", "commands")
	if _, err := os.Lstat(base); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	dir, err := projectDirectory(cwd)
	if err != nil {
		return nil, err
	}
	var rules []commandRule
	for {
		reg, err := readRegistry(registryPath(home, dir))
		if err != nil {
			return nil, err
		}
		local, err := projectRules(home, dir, reg, "")
		if err != nil {
			return nil, err
		}
		for _, r := range local {
			if r.Enabled && (o.client == "" || r.Agent == "all" || r.Agent == o.client) {
				rules = append(rules, r)
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return rules, nil
}

const uncertainCommand = "?"

// The command is never executed or expanded. Only an executable position
// can match. Walk nested calls (including substitutions) even inside echo.
func matchCommands(file *syntax.File, rules []commandRule, depth int) string {
	var hit string
	syntax.Walk(file, func(node syntax.Node) bool {
		if hit != "" {
			return false
		}
		if call, ok := node.(*syntax.CallExpr); ok {
			hit = matchCall(call.Args, rules, depth)
		}
		return hit == ""
	})
	return hit
}

func nestedMatch(script string, rules []commandRule, depth int) string {
	if depth >= 12 {
		return uncertainCommand
	}
	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil {
		return uncertainCommand
	}
	return matchCommands(file, rules, depth+1)
}

func gitCommitPrefix(prefix []string) bool {
	return len(prefix) >= 2 && prefix[0] == "git" && prefix[1] == "commit"
}

// Locate a possible commit without applying Git options. In particular -C
// can change the repository, so never authorize it against the caller's cwd.
func skipGitOptions(args []*syntax.Word) ([]*syntax.Word, bool) {
	for len(args) > 0 {
		arg, known := literalShellWord(args[0].Parts)
		if !known || !strings.HasPrefix(arg, "-") {
			break
		}
		args = args[1:]
		switch arg {
		case "--version", "-v", "--help", "-h", "--exec-path", "--html-path", "--man-path", "--info-path":
			return nil, true // These queries never dispatch a subcommand.
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env", "--shallow-file", "--attr-source":
			if len(args) == 0 {
				return nil, false
			}
			args = args[1:]
		case "-p", "-P", "--paginate", "--no-pager", "--bare", "--no-replace-objects",
			"--no-lazy-fetch", "--no-optional-locks", "--no-advice", "--literal-pathspecs",
			"--no-literal-pathspecs", "--glob-pathspecs", "--noglob-pathspecs", "--icase-pathspecs":
			continue
		default:
			option, _, attached := strings.Cut(arg, "=")
			if !attached {
				return nil, false // Unknown arity: do not guess where the command starts.
			}
			switch option {
			case "--list-cmds":
				return nil, true
			case "--exec-path", "--git-dir", "--work-tree", "--namespace", "--config-env", "--attr-source":
				continue
			default:
				return nil, false
			}
		}
	}
	return args, true
}

func isShellCommand(name string) bool {
	switch name {
	case "sh", "bash", "zsh", "dash", "ksh", "ash", "csh", "tcsh":
		return true
	}
	return false
}

// Extract the command string passed via -c / --command to a shell wrapper.
// In POSIX/bash/zsh/ksh, -c is a boolean option whose command string is the
// first non-option operand (even after -- or other options such as -o / --rcfile).
func shellCommandScript(words []*syntax.Word) (string, bool, bool) {
	hasC := false
	i := 0
	for ; i < len(words); i++ {
		arg, ok := literalShellWord(words[i].Parts)
		if !ok {
			return "", false, false
		}
		if arg == "--" {
			i++
			break
		}
		if arg == "-" || arg == "+" {
			if hasC {
				i++
			}
			break
		}
		if strings.HasPrefix(arg, "--") {
			opt, val, attached := strings.Cut(arg, "=")
			switch opt {
			case "--command":
				if attached {
					return val, true, true
				}
				hasC = true
			case "--rcfile", "--init-file":
				if !attached {
					if i+1 >= len(words) {
						return "", false, false
					}
					if _, ok := literalShellWord(words[i+1].Parts); !ok {
						return "", false, false
					}
					i++
				}
			case "--login", "--norc", "--noprofile", "--posix", "--restricted",
				"--verbose", "--noediting", "--interactive", "--version", "--help":
			default:
				if !attached {
					// Unknown long option arity: fail closed instead of guessing operand position.
					return "", false, false
				}
			}
			continue
		}
		if (strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "+")) && len(arg) > 1 {
			prefix := arg[0]
			for j := 1; j < len(arg); j++ {
				switch arg[j] {
				case 'c':
					if prefix == '-' {
						hasC = true
					}
				case 'o', 'O':
					if j+1 < len(arg) {
						j = len(arg)
					} else {
						if i+1 >= len(words) {
							return "", false, false
						}
						if _, ok := literalShellWord(words[i+1].Parts); !ok {
							return "", false, false
						}
						i++
					}
				}
			}
			continue
		}
		break
	}
	if !hasC || i >= len(words) {
		return "", false, true
	}
	script, ok := literalShellWord(words[i].Parts)
	if !ok {
		return "", false, false
	}
	return script, true, true
}

func isSuffixWrapper(name string) bool {
	switch name {
	case "xargs", "caffeinate", "ionice", "stdbuf", "strace", "chrt", "taskset", "rlwrap":
		return true
	default:
		return false
	}
}

func matchCall(words []*syntax.Word, rules []commandRule, depth int) string {
	if depth >= 12 {
		return uncertainCommand
	}
	for len(words) > 0 {
		name, known := literalShellWord(words[0].Parts)
		if !known {
			return uncertainCommand
		}
		name = filepath.Base(name)
		for _, rule := range rules {
			if name != rule.Prefix[0] {
				continue
			}
			args := words[1:]
			if rule.Prefix[0] == "git" {
				var ok bool
				args, ok = skipGitOptions(args)
				if !ok {
					return uncertainCommand
				}
			}
			matches := true
			for i, token := range rule.Prefix[1:] {
				if i >= len(args) {
					matches = false
					break
				}
				arg, ok := literalShellWord(args[i].Parts)
				if !ok {
					// A dynamic token may match. Leave the literal check to directRule.
					break
				}
				if arg != token {
					matches = false
					break
				}
			}
			if matches {
				if len(args) != len(words)-1 {
					return uncertainCommand
				}
				return rule.Name
			}
		}
		words = words[1:]
		if isShellCommand(name) {
			script, hasScript, ok := shellCommandScript(words)
			if !ok {
				return uncertainCommand
			}
			if hasScript {
				return nestedMatch(script, rules, depth)
			}
			return ""
		}
		switch name {
		case "echo", "printf", ":":
			return ""
		case "eval":
			var args []string
			for _, word := range words {
				arg, ok := literalShellWord(word.Parts)
				if !ok {
					return uncertainCommand
				}
				args = append(args, arg)
			}
			return nestedMatch(strings.Join(args, " "), rules, depth)
		case "command", "exec", "builtin", "sudo", "env", "nohup", "time", "timeout", "nice", "setsid":
			words, known = wrapperCommand(name, words)
			if !known {
				return uncertainCommand
			}
		case "xargs", "caffeinate", "ionice", "stdbuf", "strace", "chrt", "taskset", "rlwrap":
			// Conservative fail-closed suffix scan: these wrappers take platform-specific
			// options with variable arity, so any literal suffix token is treated as a
			// potential command start (which may reject benign invocations such as
			// `xargs echo <protected-cmd>` rather than risking bypass).
			for i := range words {
				arg, ok := literalShellWord(words[i].Parts)
				if !ok {
					return uncertainCommand
				}
				// Skip nested suffix wrappers unless a rule explicitly targets them;
				// subsequent iterations already inspect words[i+1:], avoiding O(2^n) blowup.
				base := filepath.Base(arg)
				if isSuffixWrapper(base) {
					targeted := false
					for _, rule := range rules {
						if rule.Prefix[0] == base {
							targeted = true
							break
						}
					}
					if !targeted {
						continue
					}
				}
				if hit := matchCall(words[i:], rules, depth+1); hit != "" {
					return hit
				}
			}
			return ""
		default:
			return ""
		}
	}
	return ""
}

// Only options taking a required value can consume the next word. Short
// options can be grouped, with the value attached to the last option.
var wrapperValues = map[string]struct {
	short string
	long  []string
}{
	"sudo":    {"CDghpRrTtuU", []string{"--close-from", "--chdir", "--group", "--host", "--prompt", "--chroot", "--role", "--command-timeout", "--type", "--user", "--other-user"}},
	"env":     {"aCSu", []string{"--argv0", "--chdir", "--split-string", "--unset"}},
	"timeout": {"ks", []string{"--kill-after", "--signal"}},
	"nice":    {"n", []string{"--adjustment"}},
	"time":    {"fo", []string{"--format", "--output"}},
	"exec":    {"a", nil},
}

func wrapperCommand(name string, words []*syntax.Word) ([]*syntax.Word, bool) {
	values := wrapperValues[name]
	options := true
	splits := 0
	for len(words) > 0 {
		arg, known := literalShellWord(words[0].Parts)
		if !known {
			return nil, false
		}
		if !options || !strings.HasPrefix(arg, "-") {
			if (name == "env" || name == "sudo") && strings.Contains(arg, "=") {
				options = false
				words = words[1:]
				continue
			}
			if name == "timeout" {
				words = words[1:] // duration
			}
			break
		}
		words = words[1:]
		if arg == "--" {
			options = false
			continue
		}
		var opt, value string
		var attached bool
		if strings.HasPrefix(arg, "--") {
			opt, value, attached = strings.Cut(arg, "=")
			if !slices.Contains(values.long, opt) {
				continue
			}
		} else {
			i := strings.IndexAny(arg, values.short)
			if i < 0 {
				continue
			}
			opt, value = "-"+arg[i:i+1], arg[i+1:]
			attached = value != ""
		}
		split := name == "env" && (opt == "-S" || opt == "--split-string")
		if !attached {
			if len(words) == 0 {
				return nil, true // no command operand
			}
			if split {
				value, known = literalShellWord(words[0].Parts)
			}
			words = words[1:]
		}
		if split {
			// env inserts split words before the original operands. They
			// may supply only assignments or part of the command prefix.
			splits++
			if !known || splits > 12 || strings.ContainsAny(value, "\\$#") {
				return nil, false
			}
			var prefix []*syntax.Word
			for word, err := range syntax.NewParser().WordsSeq(strings.NewReader(value)) {
				if err != nil {
					return nil, false
				}
				prefix = append(prefix, word)
			}
			words = append(prefix, words...)
		}
	}
	return words, true
}

func checkCommandRules(ctx context.Context, o *options, command, cwd string) (bool, error) {
	rules, err := activeCommands(o, cwd)
	if err != nil {
		return false, err
	}
	if len(rules) == 0 || o.selfTest {
		return looksLikePush(command), nil
	}
	parsed, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return false, errors.New("cannot determine protected command scope; use a direct command")
	}
	if hit := matchCommands(parsed, rules, 0); hit != "" {
		if hit == uncertainCommand {
			return false, errors.New("cannot resolve a potentially protected command; use a direct command")
		}
		rule, argv, ok := directRule(parsed, rules)
		if !ok || rule.Name != hit {
			return false, fmt.Errorf("%w: command rule %s requires one unambiguous literal command", errGateDenied, hit)
		}
		if gitCommitPrefix(rule.Prefix) && len(rule.Prefix) == 2 {
			if err := validateDirectCommitArgs(argv); err != nil {
				return false, fmt.Errorf("%w: command rule %s blocks execution; %v", errGateDenied, hit, err)
			}
		}
		if err := admitCommand(ctx, o, command, cwd, rule); err != nil {
			return false, fmt.Errorf("%w: command rule %s blocks execution; %v", errGateDenied, hit, err)
		}
		// A direct ALLOW must still satisfy any applicable Git pack.
	}
	return fileMayPush(parsed, 0), nil
}

// Do not resolve a Git action (possibly including remote refs) in projects
// without any pack installation. On uncertainty keep the legacy checks.
func mayHavePushPack(cwd, command string) bool {
	home, err := localdaemon.Home()
	if err != nil {
		return true
	}
	if os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" || hasHookEntry(&pack.Store{Home: home, Scope: "user"}) {
		return true
	}
	words, _, _ := shellWords(command)
	for i := 1; i+1 < len(words) && words[i] == "-C"; i += 2 {
		if filepath.IsAbs(words[i+1]) {
			cwd = words[i+1]
		} else {
			cwd = filepath.Join(cwd, words[i+1])
		}
	}
	dir, err := projectDirectory(cwd)
	if err != nil {
		return true
	}
	for {
		if hasHookEntry(&pack.Store{Home: home, Repo: dir, Scope: "project"}) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func hasHookEntry(store *pack.Store) bool {
	entries, err := store.Entries()
	if err != nil {
		return true
	}
	for _, e := range entries {
		if e.Enabled && e.Operation == nil && slices.Contains(e.Channels, "hook") {
			return true
		}
	}
	return false
}
