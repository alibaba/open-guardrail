package hookcmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Commit rules assess the staged change relative to HEAD for both installed
// commit packs and direct `hook add --command 'git commit'` rules. Keep
// repository contents and paths out of the request, issuance ledger and Run.
func stagedDigest(ctx context.Context, dir string, rule commandRule) (string, error) {
	if !gitCommitPrefix(rule.Prefix) {
		return "", nil
	}
	head, err := gitOutput(dir, "rev-parse", "--revs-only", "HEAD")
	if err != nil {
		return "", err
	}
	if head == "" {
		// The first commit has no parent. Do not treat a missing detached HEAD
		// or an unreadable existing commit as an initial commit.
		ref, err := gitOutput(dir, "symbolic-ref", "--quiet", "HEAD")
		if err != nil || ref == "" {
			return "", errors.New("cannot resolve Git HEAD")
		}
		head = "unborn"
	} else if !commitPattern.MatchString(head) {
		return "", errors.New("cannot resolve Git HEAD")
	}
	unmerged, err := gitOutput(dir, "ls-files", "--unmerged", "--", ":/")
	if err != nil || unmerged != "" {
		return "", errors.New("cannot verify a resolved Git index; check staged changes again")
	}

	// Hash all index entries (mode, object ID, stage and NUL-delimited path),
	// even for a nested cwd. Stream to avoid buffering or truncating large indexes.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", head)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "--stage", "--full-name", "-z", "--", ":/")
	cmd.Stdout = h
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return "", errors.New("cannot read staged Git content")
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (a commandAction) verifyStaged(ctx context.Context, dir string, rule commandRule) error {
	digest, err := stagedDigest(ctx, dir, rule)
	if err != nil {
		return err
	}
	if a.StagedDigest != digest {
		return errors.New("Git HEAD or staged content changed; check the command again")
	}
	return nil
}

var errCommitBypassIndex = errors.New("stage changes with git add before running git commit; -a/--all, --include, --only, --patch, --interactive, --pathspec-from-file and pathspec arguments bypass the verified staged index")

// Reject git commit options or positional pathspecs that commit unstaged
// working-tree changes directly instead of the verified Git index.
func validateDirectCommitArgs(argv []string) error {
	if len(argv) < 2 || argv[0] != "git" || argv[1] != "commit" {
		return nil
	}
	args := argv[2:]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			if i+1 < len(args) {
				return errCommitBypassIndex
			}
			return nil
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			return errCommitBypassIndex
		}
		if strings.HasPrefix(arg, "--") {
			opt, _, attached := strings.Cut(arg, "=")
			switch opt {
			case "--all", "--include", "--only", "--patch", "--interactive", "--pathspec-from-file", "--pathspec-file-nul":
				return errCommitBypassIndex
			case "--message", "--file", "--reuse-message", "--reedit-message", "--template",
				"--author", "--date", "--cleanup", "--fixup", "--squash", "--trailer":
				if !attached {
					if i+1 >= len(args) {
						return errors.New("incomplete git commit option; pass a complete direct command")
					}
					i++
				}
			case "--untracked-files", "--gpg-sign", "--signoff", "--no-signoff", "--verbose", "--quiet",
				"--no-verify", "--verify", "--edit", "--no-edit", "--amend", "--allow-empty",
				"--allow-empty-message", "--status", "--no-status", "--no-post-rewrite", "--no-gpg-sign",
				"--dry-run", "--short", "--branch", "--porcelain", "--long", "--reset-author", "--null",
				"--ahead-behind", "--no-ahead-behind", "--renormalize", "--no-renormalize":
			default:
				return fmt.Errorf("unsupported git commit option %q; stage changes with git add and use standard commit options", arg)
			}
			continue
		}
		// Short option group (e.g. -m, -sm, -am, -m"msg").
		short := arg[1:]
		for j := 0; j < len(short); j++ {
			switch short[j] {
			case 'a', 'i', 'o', 'p':
				return errCommitBypassIndex
			case 'm', 'F', 'C', 'c', 't':
				if j+1 < len(short) {
					// Attached option value consumes the rest of this word.
					j = len(short)
				} else {
					if i+1 >= len(args) {
						return errors.New("incomplete git commit option; pass a complete direct command")
					}
					i++
				}
			case 'S', 'u':
				// Optional attached argument; standalone -S / -u does not consume the next word.
				j = len(short)
			case 's', 'v', 'q', 'n', 'e', 'z':
			default:
				return fmt.Errorf("unsupported git commit option %q; stage changes with git add and use standard commit options", arg)
			}
		}
	}
	return nil
}
