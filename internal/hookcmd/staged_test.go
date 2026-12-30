package hookcmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/alibaba/open-guardrail/internal/pack"
)

func TestStagedIdentityScope(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	rule := commandRule{Name: "custom-review", Prefix: []string{"git", "commit"}, Operation: &pack.Operation{Command: "git commit"}}
	directCommit := commandRule{Name: rule.Name, Prefix: rule.Prefix}
	for _, other := range []commandRule{
		{Name: "artifact-promotion", Prefix: []string{"artifact", "promote"}, Operation: &pack.Operation{Command: "artifact promote"}},
		{Name: "review", Prefix: []string{"git", "push"}, Operation: &pack.Operation{Command: "git push"}},
	} {
		if digest, err := stagedDigest(ctx, dir, other); err != nil || digest != "" {
			t.Fatal("unrelated rules must not require Git")
		}
	}
	for _, commitRule := range []commandRule{rule, directCommit} {
		if _, err := stagedDigest(ctx, dir, commitRule); err == nil {
			t.Fatalf("missing repository accepted for %+v", commitRule)
		}
	}
	repo, base, _ := gitFixture(t)
	// A local variant of the original pack can register a longer prefix.
	specific := commandRule{Name: "test-integrity-gate", Prefix: []string{"git", "commit", "docs.py"}, Operation: &pack.Operation{Command: "git commit docs.py"}}
	digest, err := stagedDigest(ctx, repo, specific)
	if err != nil || digest == "" {
		t.Fatalf("missing snapshot for longer prefix: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "docs.py"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "add", "docs.py")
	if err := (commandAction{StagedDigest: digest}).verifyStaged(ctx, repo, specific); err == nil {
		t.Fatal("longer prefix missed restaging")
	}
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	current := func() commandAction {
		t.Helper()
		digest, err := stagedDigest(ctx, sub, rule)
		if err != nil || digest == "" {
			t.Fatal("missing snapshot", err)
		}
		return commandAction{StagedDigest: digest}
	}
	if err := (commandAction{}).verifyStaged(ctx, sub, rule); err == nil {
		t.Fatal("legacy request should require a fresh check")
	}
	before := current()
	gitTest(t, repo, "update-ref", "HEAD", base)
	if err := before.verifyStaged(ctx, sub, rule); err == nil {
		t.Fatal("HEAD changed with identical tree")
	}
	before = current()
	if err := os.WriteFile(filepath.Join(repo, "file with spaces"), []byte{0, 1, 2}, 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "add", "file with spaces")
	if err := before.verifyStaged(ctx, sub, rule); err == nil {
		t.Fatal("missed change outside nested directory")
	}
	before = current()
	gitTest(t, repo, "update-index", "--chmod=+x", "file with spaces")
	if err := before.verifyStaged(ctx, sub, rule); err == nil {
		t.Fatal("missed mode change")
	}
	// Direct hook add git commit rules must also bind staged content.
	directDigest, err := stagedDigest(ctx, sub, directCommit)
	if err != nil || directDigest == "" {
		t.Fatalf("direct git commit rule missed staged digest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "file with spaces"), []byte{9, 9, 9}, 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "add", "file with spaces")
	if err := (commandAction{StagedDigest: directDigest}).verifyStaged(ctx, sub, directCommit); err == nil {
		t.Fatal("direct git commit rule missed restaged content")
	}
}

func TestValidateDirectCommitArgs(t *testing.T) {
	for _, argv := range [][]string{
		{"git", "commit", "-m", "fix"},
		{"git", "commit", "-mfix"},
		{"git", "commit", "-sm", "all fixes"},
		{"git", "commit", "--message=all fixes", "--amend", "--no-verify"},
		{"git", "commit", "-S", "-m", "signed", "--trailer", "Co-authored-by: test"},
		{"git", "commit", "--allow-empty", "--no-edit", "--"},
	} {
		if err := validateDirectCommitArgs(argv); err != nil {
			t.Errorf("%v: unexpected error %v", argv, err)
		}
	}
	for _, argv := range [][]string{
		{"git", "commit", "-a", "-m", "fix"},
		{"git", "commit", "-am", "fix"},
		{"git", "commit", "-sam", "fix"},
		{"git", "commit", "--all", "-m", "fix"},
		{"git", "commit", "-i", "foo.go", "-m", "fix"},
		{"git", "commit", "--include", "foo.go", "-m", "fix"},
		{"git", "commit", "-o", "foo.go", "-m", "fix"},
		{"git", "commit", "--only", "foo.go", "-m", "fix"},
		{"git", "commit", "-p"},
		{"git", "commit", "--patch"},
		{"git", "commit", "--interactive"},
		{"git", "commit", "--pathspec-from-file=paths.txt", "-m", "fix"},
		{"git", "commit", "foo.go", "-m", "fix"},
		{"git", "commit", "-m", "fix", "--", "foo.go"},
		{"git", "commit", "--unknown-flag", "-m", "fix"},
	} {
		if err := validateDirectCommitArgs(argv); err == nil {
			t.Errorf("%v: expected index-bypass commit args to be rejected", argv)
		}
	}
}
