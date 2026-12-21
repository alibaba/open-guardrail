package hookcmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// Commit packs assess the staged change relative to HEAD. Match the registered
// prefix, so new commit packs get the same protection regardless of name. Keep
// repository contents and paths out of the request, issuance ledger and Run.
func stagedDigest(ctx context.Context, dir string, rule commandRule) (string, error) {
	if rule.Operation == nil || !gitCommitPrefix(rule.Prefix) {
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
