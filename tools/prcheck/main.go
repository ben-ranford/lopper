package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/ben-ranford/lopper/internal/prmetadata"
	"github.com/ben-ranford/lopper/internal/safeio"
)

var titlePattern = regexp.MustCompile(`^(feat|preview|fix|perf|docs|refactor|revert|test|ci|build|chore)(\([a-z0-9][a-z0-9._/-]*\))?!?: [^\s].+$`)
var breakingPreviewTitlePattern = regexp.MustCompile(`^preview(?:\([a-z0-9][a-z0-9._/-]*\))?!:`)
var releasePleaseTitlePattern = regexp.MustCompile(`^chore\(main\): release [0-9]+\.[0-9]+\.[0-9]+$`)

var placeholderTexts = []string{
	"Describe the problem and the intent of this change. Use `N/A` only when the section truly does not apply.",
	"Describe the problem and the intent of this change.",
	"Commands and checks run:",
	"Additional manual validation:",
}

var requiredHeadings = []string{
	"Summary",
	"Changes",
	"Validation",
	"Risk and compatibility",
	"Checklist",
}

var requiredRiskFields = []string{
	"Breaking changes",
	"Migration required",
	"Performance impact",
	"Memory benchmark impact",
}

var requiredChecklistItems = []string{
	"Tests added/updated for behavior changes",
	"Docs updated (README/docs/schema) if needed",
	"`memory-approved` requested/applied if intentional memory benchmark regressions exceed CI thresholds",
	"No unrelated changes included",
	"Ready for review",
}

type repoMergePolicy struct {
	allowMergeCommit       string
	allowRebaseMerge       string
	allowSquashMerge       string
	squashMergeCommitTitle string
}

type releasePleaseIdentity struct {
	headRepositoryFullName string
	repositoryFullName     string
}

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stderr))
}

func run(args []string, getenv func(string) string, stderr io.Writer) int {
	fs := flag.NewFlagSet("prcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	exemptionLabelDefault := getenv("PR_REGRESSION_EXEMPT_LABEL")
	if exemptionLabelDefault == "" {
		exemptionLabelDefault = "false"
	}
	title := fs.String("title", strings.TrimSpace(getenv("PR_TITLE")), "pull request title")
	headRef := fs.String("head-ref", strings.TrimSpace(getenv("PR_HEAD_REF")), "pull request head ref")
	headSHA := fs.String("head-sha", getenv("PR_HEAD_SHA"), "pull request head SHA requiring a local-check declaration")
	headRepositoryFullName := fs.String("head-repo-full-name", strings.TrimSpace(getenv("PR_HEAD_REPO_FULL_NAME")), "pull request head repository full name")
	repositoryFullName := fs.String("repo-full-name", strings.TrimSpace(getenv("REPOSITORY_FULL_NAME")), "repository full name")
	bodyFile := fs.String("body-file", "", "path to a file containing the pull request body")
	exemptionLabel := fs.String("regression-exempt-label", exemptionLabelDefault, "whether the pull request has the maintainer-controlled regression-exempt label")
	checkRepoPolicy := fs.Bool("check-repo-policy", false, "validate repository merge policy")
	allowMergeCommit := fs.String("allow-merge-commit", strings.TrimSpace(getenv("REPO_ALLOW_MERGE_COMMIT")), "whether the repository allows merge commits")
	allowRebaseMerge := fs.String("allow-rebase-merge", strings.TrimSpace(getenv("REPO_ALLOW_REBASE_MERGE")), "whether the repository allows rebase merges")
	allowSquashMerge := fs.String("allow-squash-merge", strings.TrimSpace(getenv("REPO_ALLOW_SQUASH_MERGE")), "whether the repository allows squash merges")
	squashMergeCommitTitle := fs.String("squash-merge-commit-title", strings.TrimSpace(getenv("REPO_SQUASH_MERGE_COMMIT_TITLE")), "repository default squash merge title mode")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	hasExemptionLabel, err := prmetadata.ParseRegressionExemptionLabel(*exemptionLabel)
	if err != nil {
		return writeError(stderr, "%v\n", err)
	}

	body := strings.TrimSpace(getenv("PR_BODY"))
	if *bodyFile != "" {
		data, err := safeio.ReadFileLimit(*bodyFile, 1<<20)
		if err != nil {
			return writeError(stderr, "read PR body: %v\n", err)
		}
		body = string(data)
	}

	releaseIdentity := releasePleaseIdentity{
		headRepositoryFullName: *headRepositoryFullName,
		repositoryFullName:     *repositoryFullName,
	}

	if err := validate(*title, *headRef, body, releaseIdentity, hasExemptionLabel); err != nil {
		return writeError(stderr, "%v\n", err)
	}
	if *headSHA != "" && !isTrustedReleasePleasePR(*headRef, *title, releaseIdentity) {
		if err := prmetadata.ValidateLocalChecks(body, *headSHA); err != nil {
			return writeError(stderr, "%v\n", err)
		}
	}
	if *checkRepoPolicy {
		policy := repoMergePolicy{
			allowMergeCommit:       *allowMergeCommit,
			allowRebaseMerge:       *allowRebaseMerge,
			allowSquashMerge:       *allowSquashMerge,
			squashMergeCommitTitle: *squashMergeCommitTitle,
		}
		if err := validateRepoMergePolicy(policy); err != nil {
			return writeError(stderr, "%v\n", err)
		}
	}
	return 0
}

func writeError(stderr io.Writer, format string, args ...any) int {
	if _, err := fmt.Fprintf(stderr, format, args...); err != nil {
		return 1
	}
	return 1
}

func validate(title, headRef, body string, releaseIdentity releasePleaseIdentity, hasExemptionLabel bool) error {
	var failures []string
	title = strings.TrimSpace(title)
	if !titlePattern.MatchString(title) {
		failures = append(failures, "PR title must be a Conventional Commit title using one of feat, preview, fix, perf, docs, refactor, revert, test, ci, build, or chore; use fix(scope): ... for bug fixes instead of bug: ...")
	}
	if breakingPreviewTitlePattern.MatchString(title) {
		failures = append(failures, "Preview PR titles must not use a breaking-change marker; graduate the feature with feat(flags): ... before requesting a larger version bump")
	}

	if isTrustedReleasePleasePR(headRef, title, releaseIdentity) {
		if len(failures) > 0 {
			return errors.New(strings.Join(failures, "\n"))
		}
		return nil
	}

	sections := parseSections(body)
	failures = append(failures, missingHeadingFailures(sections)...)
	failures = append(failures, incompleteSectionFailures(sections)...)
	failures = append(failures, riskFieldFailures(sections)...)
	failures = append(failures, checklistFailures(sections)...)
	if err := prmetadata.ValidateRegressionRequirements(title, body, hasExemptionLabel); err != nil {
		failures = append(failures, err.Error())
	}

	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "\n"))
	}
	return nil
}

func missingHeadingFailures(sections map[string]string) []string {
	var failures []string
	for _, heading := range requiredHeadings {
		if _, ok := sections[heading]; !ok {
			failures = append(failures, fmt.Sprintf("PR body is missing required template section %q", heading))
		}
	}
	return failures
}

func incompleteSectionFailures(sections map[string]string) []string {
	var failures []string
	for _, heading := range []string{"Summary", "Changes", "Validation"} {
		content, ok := sections[heading]
		if !ok {
			continue
		}
		if !hasMeaningfulContent(content) {
			failures = append(failures, fmt.Sprintf("PR section %q must be completed; keep the heading and replace placeholder text with real content or N/A", heading))
		}
	}
	return failures
}

func riskFieldFailures(sections map[string]string) []string {
	content, ok := sections["Risk and compatibility"]
	if !ok {
		return nil
	}
	message := `Risk and compatibility field %q must be present and filled, using N/A or None when there is no impact`
	return requiredItemFailures(content, requiredRiskFields, fieldHasValue, message)
}

func checklistFailures(sections map[string]string) []string {
	content, ok := sections["Checklist"]
	if !ok {
		return nil
	}
	return requiredItemFailures(content, requiredChecklistItems, checkedChecklistItem, `Checklist item %q must be present and checked`)
}

func requiredItemFailures(content string, items []string, valid func(string, string) bool, message string) []string {
	var failures []string
	for _, item := range items {
		if !valid(content, item) {
			failures = append(failures, fmt.Sprintf(message, item))
		}
	}
	return failures
}

func isTrustedReleasePleasePR(headRef, title string, identity releasePleaseIdentity) bool {
	if strings.TrimSpace(headRef) != "release-please--branches--main" {
		return false
	}
	if !releasePleaseTitlePattern.MatchString(strings.TrimSpace(title)) {
		return false
	}
	headRepositoryFullName := strings.TrimSpace(identity.headRepositoryFullName)
	repositoryFullName := strings.TrimSpace(identity.repositoryFullName)
	return headRepositoryFullName != "" && headRepositoryFullName == repositoryFullName
}

func parseSections(body string) map[string]string {
	sections := make(map[string]string)
	var current string
	var b strings.Builder

	flush := func() {
		if current == "" {
			return
		}
		sections[current] = strings.TrimSpace(b.String())
		b.Reset()
	}

	for _, line := range strings.Split(body, "\n") {
		if heading, ok := parseH2(line); ok {
			flush()
			current = heading
			continue
		}
		if current != "" {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	flush()

	return sections
}

func parseH2(line string) (string, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ") {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(line, "## ")), true
}

func hasMeaningfulContent(content string) bool {
	content = stripCodeFences(content)
	for _, placeholder := range placeholderTexts {
		content = strings.ReplaceAll(content, placeholder, "")
	}
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "-" {
			continue
		}
		if strings.HasPrefix(trimmed, "<!--") && strings.HasSuffix(trimmed, "-->") {
			continue
		}
		return true
	}
	return false
}

func stripCodeFences(content string) string {
	var kept []string
	inFence := false
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if !inFence {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func fieldHasValue(content, field string) bool {
	pattern := regexp.MustCompile(`(?m)^-\s*` + regexp.QuoteMeta(field) + `:\s*(.+)$`)
	match := pattern.FindStringSubmatch(content)
	if len(match) != 2 {
		return false
	}
	value := strings.TrimSpace(match[1])
	return value != ""
}

func checkedChecklistItem(content, item string) bool {
	pattern := regexp.MustCompile(`(?mi)^-\s*\[[x]\]\s*` + regexp.QuoteMeta(item) + `\s*$`)
	return pattern.MatchString(content)
}

func validateRepoMergePolicy(policy repoMergePolicy) error {
	var failures []string
	failures = append(failures, repoPolicyExpectationFailure(policy.allowSquashMerge, "true", "Repository must allow squash merges so release-please sees a single PR title-derived commit on main")...)
	failures = append(failures, repoPolicyExpectationFailure(policy.allowMergeCommit, "false", "Repository must disable merge commits so merged PRs cannot bypass the squash-title release policy")...)
	failures = append(failures, repoPolicyExpectationFailure(policy.allowRebaseMerge, "false", "Repository must disable rebase merges so merged PRs cannot bypass the squash-title release policy")...)
	failures = append(failures, repoPolicyExpectationFailure(policy.squashMergeCommitTitle, "PR_TITLE", "Repository squash merge titles must default to the PR title so release-please sees the validated Conventional Commit title")...)
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "\n"))
	}
	return nil
}

func repoPolicyExpectationFailure(actual, expected, message string) []string {
	actual = strings.TrimSpace(actual)
	if actual == expected {
		return nil
	}
	if actual == "" {
		return []string{fmt.Sprintf("%s (expected %q, got empty value)", message, expected)}
	}
	return []string{fmt.Sprintf("%s (expected %q, got %q)", message, expected, actual)}
}
