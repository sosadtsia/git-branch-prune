// Command git-branch-prune deletes local git branches not listed in a YAML allowlist.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var keepHeaderRx = regexp.MustCompile(`(?i)^keep\s*:\s*$`)

func main() {
	cfgPath := flag.String("config", "branches.yaml", "YAML file with a `keep:` list of branch names")
	repo := flag.String("repo", ".", "path to git repository (working tree)")
	dryRun := flag.Bool("dry-run", true, "only print branches that would be deleted (default on); overridden by -apply")
	apply := flag.Bool("apply", false, "delete branches (runs git branch -d/-D; ignores -dry-run)")
	force := flag.Bool("force", false, "always use git branch -D (skip safe -d); without this, unmerged branches still get -D after -d fails")
	flag.Parse()

	if !*dryRun && !*apply {
		fmt.Fprintln(os.Stderr, "git-branch-prune: invalid: -dry-run=false without -apply (nothing to do)")
		os.Exit(2)
	}

	if err := run(*cfgPath, *repo, *apply, *force); err != nil {
		fmt.Fprintf(os.Stderr, "git-branch-prune: %v\n", err)
		os.Exit(1)
	}
}

func run(cfgPath, repo string, apply, force bool) error {
	absRepo, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	if err := gitOK(absRepo); err != nil {
		return err
	}

	keep, err := loadKeepSet(cfgPath)
	if err != nil {
		return err
	}
	if len(keep) == 0 {
		return errors.New("no branches in keep list (refusing to delete everything)")
	}

	current, err := gitBranchShowCurrent(absRepo)
	if err != nil {
		return err
	}
	if current != "" && !keep[current] {
		return fmt.Errorf(
			"current branch %q is not in the keep list; switch to a kept branch first",
			current,
		)
	}

	branches, err := gitLocalBranches(absRepo)
	if err != nil {
		return err
	}

	var toDelete []string
	for _, b := range branches {
		if keep[b] {
			continue
		}
		toDelete = append(toDelete, b)
	}
	slices.Sort(toDelete)

	if len(toDelete) == 0 {
		fmt.Println("nothing to delete")
		return nil
	}

	if !apply {
		fmt.Fprintln(os.Stderr, "dry-run: branches to delete (pass -apply to remove):")
	}

	for _, b := range toDelete {
		if apply {
			if err := deleteLocalBranch(absRepo, b, force); err != nil {
				return err
			}
			fmt.Printf("deleted %s\n", b)
		} else {
			fmt.Printf("would delete %s\n", b)
		}
	}

	return nil
}

// deleteLocalBranch removes a local branch. If force is false, it tries git branch -d
// first and retries with -D when Git reports the branch is not fully merged.
func deleteLocalBranch(repo, branch string, force bool) error {
	if force {
		out, err := gitInRepoCombined(repo, "branch", "-D", branch)
		if err != nil {
			return fmt.Errorf("git branch -D %q: %w\n%s", branch, err, out)
		}
		return nil
	}

	out, err := gitInRepoCombined(repo, "branch", "-d", branch)
	if err == nil {
		return nil
	}

	if strings.Contains(strings.ToLower(out), "not fully merged") {
		fmt.Fprintf(os.Stderr, "git-branch-prune: %q not fully merged; retrying with -D\n", branch)
		out2, err2 := gitInRepoCombined(repo, "branch", "-D", branch)
		if err2 != nil {
			return fmt.Errorf("git branch -D %q: %w\n%s", branch, err2, out2)
		}
		return nil
	}

	return fmt.Errorf("git branch -d %q: %w\n%s", branch, err, out)
}

func loadKeepSet(path string) (keep map[string]bool, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("config %s: %w", path, err)
		}
	}()

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	names, err := parseKeepYAML(data)
	if err != nil {
		return nil, err
	}
	return branchNamesToSet(names)
}

// parseKeepYAML parses a small YAML subset (stdlib only): either
//
//	keep:
//	  - branch-a
//	  - branch-b
//
// or a root-level list:
//
//	- branch-a
//	- branch-b
//
// Empty lines and # comments are ignored. A line "---" / "..." is ignored.
func parseKeepYAML(data []byte) ([]string, error) {
	raw := strings.TrimPrefix(string(data), "\ufeff")
	const (
		top = iota
		inKeep
		inRootList
		done
	)
	mode := top
	var names []string

	for _, ln := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(stripYAMLComment(ln))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == "---" || line == "..." {
			continue
		}

		switch mode {
		case top:
			if isKeepHeader(line) {
				mode = inKeep
				continue
			}
			if strings.HasPrefix(line, "- ") {
				mode = inRootList
				n, ok := yamlListItemBranch(line)
				if !ok {
					return nil, fmt.Errorf("invalid list item: %q", line)
				}
				names = append(names, n)
				continue
			}
			return nil, fmt.Errorf("expected 'keep:' or root list item '- name', got %q", line)

		case inKeep:
			if strings.HasPrefix(line, "- ") {
				n, ok := yamlListItemBranch(line)
				if !ok {
					return nil, fmt.Errorf("invalid list item under keep: %q", line)
				}
				names = append(names, n)
				continue
			}
			mode = done
			fallthrough
		case done:
			continue

		case inRootList:
			if strings.HasPrefix(line, "- ") {
				n, ok := yamlListItemBranch(line)
				if !ok {
					return nil, fmt.Errorf("invalid list item: %q", line)
				}
				names = append(names, n)
				continue
			}
			return nil, fmt.Errorf("invalid line in root list: %q", line)
		default:
			return nil, errors.New("internal parser state error")
		}
	}

	if len(names) == 0 {
		return nil, errors.New("no branch names found (need `keep:` with list or root `- name` entries)")
	}
	return names, nil
}

func stripYAMLComment(line string) string {
	if i := strings.Index(line, " #"); i >= 0 {
		return line[:i]
	}
	return line
}

func isKeepHeader(line string) bool {
	return keepHeaderRx.MatchString(line)
}

// yamlListItemBranch parses "- branchname" or "- 'name with spaces'" (trailing inline
// comment on the line should already be stripped).
func yamlListItemBranch(line string) (string, bool) {
	if !strings.HasPrefix(line, "- ") {
		return "", false
	}
	rest := strings.TrimSpace(line[2:])
	if rest == "" {
		return "", false
	}
	if len(rest) >= 2 && rest[0] == '\'' && rest[len(rest)-1] == '\'' {
		return rest[1 : len(rest)-1], true
	}
	if len(rest) >= 2 && rest[0] == '"' && rest[len(rest)-1] == '"' {
		return rest[1 : len(rest)-1], true
	}
	return rest, true
}

func branchNamesToSet(names []string) (map[string]bool, error) {
	out := make(map[string]bool)
	for _, b := range names {
		b = strings.TrimSpace(b)
		if b != "" {
			out[b] = true
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no non-empty branch names after trimming")
	}
	return out, nil
}

func gitOK(repo string) error {
	_, err := gitInRepoCombined(repo, "rev-parse", "--git-dir")
	return err
}

func gitBranchShowCurrent(repo string) (string, error) {
	out, err := gitInRepoOutput(repo, "branch", "--show-current")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func gitLocalBranches(repo string) ([]string, error) {
	out, err := gitInRepoOutput(repo, "for-each-ref", "refs/heads/", "--format=%(refname:short)")
	if err != nil {
		return nil, err
	}
	var branches []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			branches = append(branches, line)
		}
	}
	return branches, nil
}

func gitInRepoOutput(repo string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

func gitInRepoCombined(repo string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}
