package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Client wraps git operations for a single repository.
type Client struct {
	repoURL string
	workDir string
	repoDir string
}

// NewClient creates a new git client. workDir is the base directory for cached repos.
func NewClient(repoURL, workDir string) *Client {
	// Derive a stable directory name from the repo URL
	safe := strings.NewReplacer("/", "_", ":", "_", "@", "_", ".", "_").Replace(repoURL)
	repoDir := filepath.Join(workDir, safe)
	return &Client{
		repoURL: repoURL,
		workDir: workDir,
		repoDir: repoDir,
	}
}

// Prepare clones the repo if not present, or fetches updates.
func (c *Client) Prepare(ctx context.Context) error {
	if err := os.MkdirAll(c.workDir, 0o755); err != nil {
		return fmt.Errorf("creating work dir: %w", err)
	}

	if _, err := os.Stat(c.repoDir); os.IsNotExist(err) {
		return c.clone(ctx)
	}
	return c.fetch(ctx)
}

func (c *Client) clone(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "git", "clone", "--bare", c.repoURL, c.repoDir)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git clone: %w", err)
	}
	return nil
}

func (c *Client) fetch(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "git", "-C", c.repoDir, "fetch", "--all", "--prune")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git fetch: %w", err)
	}
	return nil
}

// ResolveCommit resolves a ref (branch, tag, short hash) to full SHA.
func (c *Client) ResolveCommit(ctx context.Context, ref string) (string, error) {
	out, err := c.run(ctx, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("resolving %q: %w", ref, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// MergeBase finds the common ancestor of two commits.
func (c *Client) MergeBase(ctx context.Context, a, b string) (string, error) {
	out, err := c.run(ctx, "merge-base", a, b)
	if err != nil {
		return "", fmt.Errorf("merge-base %s %s: %w", a, b, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// IsAncestor returns true if a is an ancestor of b.
func (c *Client) IsAncestor(ctx context.Context, a, b string) bool {
	cmd := exec.CommandContext(ctx, "git", "-C", c.repoDir, "merge-base", "--is-ancestor", a, b)
	return cmd.Run() == nil
}

// DiffOutput runs git diff and returns raw unified diff output.
func (c *Client) DiffOutput(ctx context.Context, oldCommit, newCommit string, contextLines int) ([]byte, error) {
	unified := fmt.Sprintf("--unified=%d", contextLines)
	out, err := c.run(ctx, "diff", unified,
		"--diff-filter=ACDMRT",
		"--find-renames=50%",
		fmt.Sprintf("%s..%s", oldCommit, newCommit),
		"--", "*.go",
	)
	if err != nil {
		return nil, fmt.Errorf("git diff: %w", err)
	}
	return out, nil
}

// ShowFile returns the contents of a file at a given commit.
func (c *Client) ShowFile(ctx context.Context, commit, filePath string) ([]byte, error) {
	ref := fmt.Sprintf("%s:%s", commit, filePath)
	out, err := c.run(ctx, "show", ref)
	if err != nil {
		return nil, fmt.Errorf("git show %s: %w", ref, err)
	}
	return out, nil
}

// ChangedFiles returns the list of changed .go files between two commits.
func (c *Client) ChangedFiles(ctx context.Context, oldCommit, newCommit string) ([]string, error) {
	out, err := c.run(ctx, "diff", "--name-only",
		"--diff-filter=ACDMRT",
		fmt.Sprintf("%s..%s", oldCommit, newCommit),
		"--", "*.go",
	)
	if err != nil {
		return nil, fmt.Errorf("git diff --name-only: %w", err)
	}

	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	fullArgs := append([]string{"-C", c.repoDir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RepoDir returns the local path of the bare clone.
func (c *Client) RepoDir() string {
	return c.repoDir
}
