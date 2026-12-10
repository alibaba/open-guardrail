package ctlcmd

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
)

// RunExternalPlugin invokes a PATH plugin without a shell. The caller owns
// command discovery and supplies only context safe for the child process.
func RunExternalPlugin(prefix, name string, args []string, context map[string]string, stdin io.Reader, stdout, stderr io.Writer) (bool, int) {
	if name == "" || strings.ContainsAny(name, `/\\`) || strings.HasPrefix(name, "-") {
		return false, 0
	}
	path, err := exec.LookPath(prefix + "-" + name)
	if err != nil {
		return false, 0
	}
	command := exec.Command(path, args...)
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, stderr
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := context[key]; !replaced {
			command.Env = append(command.Env, entry)
		}
	}
	for key, value := range context {
		command.Env = append(command.Env, key+"="+value)
	}
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return true, exit.ExitCode()
		}
		return true, 1
	}
	return true, 0
}
