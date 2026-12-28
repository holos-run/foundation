package convert

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// String is a line for people.
func (r Result) String() string {
	return fmt.Sprintf("%s %s: %d objects, the same as upstream", r.Name, r.Upstream.Version, r.Objects)
}

// report is the text of a pull request.
func (r Result) report() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Convert `%s` from upstream %s.\n\n", r.Name, r.Upstream.Version)
	fmt.Fprintf(&b, "- Upstream: %s\n- SHA-256: `%s`\n", r.Upstream.url(), r.Upstream.SHA256)
	fmt.Fprintf(&b, "- Objects: %d. With the defaults, the package gives the same ones as upstream, apart from the digests of images.\n", r.Objects)
	for _, l := range []struct {
		title string
		items []string
	}{
		{"Chart values that a site can set", r.Parameters},
		{"Chart values that a site must set", r.Required},
		{"Options that a site can turn on, each compared with upstream too, alone and with the others", r.Options},
		{"Objects that `package.yaml` changes", r.Patched},
		{"Objects that `package.yaml` adds", r.Extra},
		{"Images that upstream names by a tag alone, with the digest that the package adds", r.Images},
		{"Helm hooks that the package leaves out", r.Hooks},
	} {
		if len(l.items) > 0 {
			fmt.Fprintf(&b, "- %s: `%s`\n", l.title, strings.Join(l.items, "`, `"))
		}
	}
	return b.String()
}

// PullRequest opens a pull request on GitHub with the changes in dirs, and
// returns its URL. The results are those of the conversions in dirs, which all
// have the same upstream version. It is for a job on GitHub: the commit goes through GitHub's
// API, which signs it, since main takes only signed commits and a job has no
// key. The commit is on top of HEAD, which GitHub must have.
//
// It needs git, and gh with a token that can write contents and pull requests.
func PullRequest(ctx context.Context, dirs []string, results []Result) (string, error) {
	changes, err := changedFiles(ctx, dirs)
	if err != nil {
		return "", err
	}
	if len(changes.Additions)+len(changes.Deletions) == 0 {
		return "", fmt.Errorf("%s has no change to open a pull request for", strings.Join(dirs, ", "))
	}
	var names, reports []string
	for _, r := range results {
		names = append(names, r.Name)
		reports = append(reports, r.report())
	}
	version, report := results[0].Upstream.Version, strings.Join(reports, "\n")
	head, err := output(ctx, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	repo, err := output(ctx, nil, "gh", "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner")
	if err != nil {
		return "", err
	}
	branch := "convert/" + strings.Join(names, "-") + "-" + version
	title := "Convert " + strings.Join(names, ", ") + " " + version

	if _, err := output(ctx, nil, "gh", "api", "repos/"+repo+"/git/refs",
		"-f", "ref=refs/heads/"+branch, "-f", "sha="+head); err != nil {
		return "", fmt.Errorf("make the branch %s, which must not exist: %w", branch, err)
	}
	request, err := json.Marshal(map[string]any{
		"query": `mutation($input: CreateCommitOnBranchInput!) {
			createCommitOnBranch(input: $input) { commit { oid } }
		}`,
		"variables": map[string]any{"input": map[string]any{
			"branch":          map[string]any{"repositoryNameWithOwner": repo, "branchName": branch},
			"expectedHeadOid": head,
			"message":         map[string]any{"headline": title, "body": report},
			"fileChanges":     changes,
		}},
	})
	if err != nil {
		return "", err
	}
	if _, err := output(ctx, request, "gh", "api", "graphql", "--input", "-"); err != nil {
		return "", fmt.Errorf("commit to the branch %s: %w", branch, err)
	}
	return output(ctx, []byte(report), "gh", "pr", "create",
		"--head", branch, "--title", title, "--body-file", "-")
}

// fileChanges is the FileChanges of GitHub's GraphQL API.
type fileChanges struct {
	Additions []fileAddition `json:"additions"`
	Deletions []fileDeletion `json:"deletions"`
}

type fileAddition struct {
	Path     string `json:"path"`
	Contents string `json:"contents"` // base64
}

type fileDeletion struct {
	Path string `json:"path"`
}

// changedFiles returns what changed in dirs since HEAD.
func changedFiles(ctx context.Context, dirs []string) (fileChanges, error) {
	c := fileChanges{Additions: []fileAddition{}, Deletions: []fileDeletion{}}
	root, err := output(ctx, nil, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return c, err
	}
	status, err := output(ctx, nil, "git", append([]string{"status", "--porcelain", "--no-renames", "--untracked-files=all", "-z", "--"}, dirs...)...)
	if err != nil {
		return c, err
	}
	for _, line := range strings.Split(status, "\x00") {
		if len(line) < 4 {
			continue
		}
		name := line[3:] // after two letters and a space, from the root
		b, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			c.Deletions = append(c.Deletions, fileDeletion{Path: name})
			continue
		}
		if err != nil {
			return c, err
		}
		c.Additions = append(c.Additions, fileAddition{Path: name, Contents: base64.StdEncoding.EncodeToString(b)})
	}
	return c, nil
}

// output runs a command and returns what it prints, without the last newline.
func output(ctx context.Context, stdin []byte, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, args[0], err, strings.TrimSpace(stderr.String()+string(b)))
	}
	return strings.TrimRight(string(b), "\n"), nil
}
