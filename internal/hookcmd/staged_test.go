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
	for _, other := range []commandRule{
		{Name: rule.Name, Prefix: rule.Prefix},
		{Name: "artifact-promotion", Prefix: []string{"artifact", "promote"}, Operation: &pack.Operation{Command: "artifact promote"}},
		{Name: "review", Prefix: []string{"git", "push"}, Operation: &pack.Operation{Command: "git push"}},
	} {
		if digest, err := stagedDigest(ctx, dir, other); err != nil || digest != "" {
			t.Fatal("unrelated rules must not require Git")
		}
	}
	if _, err := stagedDigest(ctx, dir, rule); err == nil {
		t.Fatal("missing repository")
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
}
