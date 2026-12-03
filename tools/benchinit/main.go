// Command benchinit checks typed package initialization for a reviewed move.
// The protected caller supplies the reviewed plan and the compiler evidence it
// collected from the requested revisions. Digests identify those bytes. The
// protected caller remains responsible for their provenance and for admission.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ben-ranford/lopper/internal/benchinit"
	"github.com/ben-ranford/lopper/internal/safeio"
)

const planSchema = "benchmark-initializer-move-v1"

var (
	objectID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	digestID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

type boundFile struct {
	path, digest string
}

type sideInput struct {
	tree, revision   string
	inventory, graph boundFile
	goCommand        generatedGoCommand
}

type alias struct {
	Alias, Target benchinit.Symbol
}

type movePlan struct {
	Schema, Package, Selection string
	BaseChanged, HeadChanged   []string
	Initializers, Moves        []benchinit.Pair
	BaseAliases, HeadAliases   []alias
	HarnessSources             harnessSourceDigests
	NativeInputs               map[string]nativeInputAudit
}

func main() {
	os.Exit(comparisonStatus(run(os.Args[1:], os.Stdout, os.Stderr), os.Stderr))
}

func comparisonStatus(err error, diagnostics io.Writer) int {
	if err == nil {
		return 0
	}
	if _, writeErr := fmt.Fprintln(diagnostics, err); writeErr != nil {
		return 2
	}
	if errors.Is(err, benchinit.ErrHarnessChanged) {
		return 3
	}
	return 2
}

func run(args []string, output, diagnostics io.Writer) error {
	flags := flag.NewFlagSet("benchinit", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	var planFile boundFile
	flags.StringVar(&planFile.path, "plan", "", "path to the protected, reviewed movement plan")
	flags.StringVar(&planFile.digest, "plan-sha256", "", "expected sha256 digest of the reviewed plan bytes")
	base := bindSideFlags(flags, "base")
	head := bindSideFlags(flags, "head")
	var compiler generatedGoCommand
	flags.StringVar(&compiler.bin, "go-bin", "", "absolute Go executable validated by the protected benchmark gate")
	flags.StringVar(&compiler.toolchain, "go-toolchain", "", "GOTOOLCHAIN used by the protected benchmark gate")
	flags.StringVar(&compiler.digest, "go-bin-sha256", "", "expected SHA-256 of the protected Go executable")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	plan, err := readPlan(planFile)
	if err != nil {
		return err
	}
	base.goCommand, head.goCommand = compiler, compiler
	left, err := loadSide(ctx, base, plan)
	if err != nil {
		return fmt.Errorf("base compiler evidence: %w", err)
	}
	right, err := loadSide(ctx, head, plan)
	if err != nil {
		return fmt.Errorf("head compiler evidence: %w", err)
	}
	result, err := proveMoveContext(ctx, plan, planFile.digest, left, right)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

func bindSideFlags(flags *flag.FlagSet, prefix string) *sideInput {
	input := new(sideInput)
	flags.StringVar(&input.tree, prefix+"-tree", "", "checkout that supplied the "+prefix+" compiler inputs")
	flags.StringVar(&input.revision, prefix+"-revision", "", "exact protected invocation revision for "+prefix)
	flags.StringVar(&input.inventory.path, prefix+"-inventory", "", "trusted initialization inventory for "+prefix)
	flags.StringVar(&input.inventory.digest, prefix+"-inventory-sha256", "", "expected SHA-256 identity of "+prefix+" inventory")
	flags.StringVar(&input.graph.path, prefix+"-graph", "", "trusted go list output used to generate the "+prefix+" inventory")
	flags.StringVar(&input.graph.digest, prefix+"-graph-sha256", "", "expected SHA-256 identity of "+prefix+" compiler graph")
	return input
}

func readPlan(file boundFile) (movePlan, error) {
	var plan movePlan
	data, err := readBound(file, 1<<20)
	if err != nil {
		return plan, fmt.Errorf("movement plan: %w", err)
	}
	if !utf8.Valid(data) {
		return plan, fmt.Errorf("movement plan is not valid UTF-8")
	}
	if err := decodeDocument(data, &plan, true); err != nil {
		return plan, fmt.Errorf("movement plan: %w", err)
	}
	if plan.Schema != planSchema || strings.TrimSpace(plan.Package) == "" ||
		strings.TrimSpace(plan.Selection) == "" || len(plan.Initializers) == 0 {
		return plan, fmt.Errorf("invalid benchmark initializer movement plan")
	}
	if _, err := regexp.Compile(plan.Selection); err != nil {
		return plan, fmt.Errorf("invalid benchmark selection: %w", err)
	}
	if !digestID.MatchString(plan.HarnessSources.Base) || !digestID.MatchString(plan.HarnessSources.Head) {
		return plan, fmt.Errorf("reviewed base and head harness source digests are required")
	}
	return plan, nil
}

func readBound(file boundFile, maximum int64) ([]byte, error) {
	if file.path == "" || !digestID.MatchString(file.digest) {
		return nil, fmt.Errorf("file and expected sha256 digest are required")
	}
	data, err := safeio.ReadRegularFileLimit(file.path, maximum)
	if err != nil {
		return nil, err
	}
	if sha256Digest(data) != file.digest {
		return nil, fmt.Errorf("file does not match expected SHA-256 identity")
	}
	return data, nil
}

func sha256Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func decodeDocument(data []byte, target any, disallowUnknown bool) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if disallowUnknown {
		if err := uniquePlanKeys(json.NewDecoder(bytes.NewReader(data)), 0); err != nil {
			return err
		}
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}

func uniquePlanKeys(decoder *json.Decoder, depth int) error {
	if depth > 32 {
		return fmt.Errorf("movement plan nesting limit exceeded")
	}
	value, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, compound := value.(json.Delim)
	if !compound {
		return nil
	}
	keys := make(map[string]bool)
	for decoder.More() {
		if delimiter == '{' {
			if err := readPlanKey(decoder, keys); err != nil {
				return err
			}
		}
		if err := uniquePlanKeys(decoder, depth+1); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

func readPlanKey(decoder *json.Decoder, keys map[string]bool) error {
	member, err := decoder.Token()
	if err != nil {
		return err
	}
	name, ok := member.(string)
	key := strings.ToLower(name)
	if !ok || strings.IndexFunc(name, func(r rune) bool { return r > 127 }) >= 0 || keys[key] {
		return fmt.Errorf("invalid or duplicate movement plan key %q", name)
	}
	keys[key] = true
	return nil
}

func verifyCheckout(ctx context.Context, tree, revision string) error {
	if tree == "" || !objectID.MatchString(revision) {
		return fmt.Errorf("checkout and full Git object identity are required")
	}
	result, err := gitObjectOutput(ctx, tree, "rev-parse", "--show-prefix", "--verify", "HEAD^{commit}")
	lines := strings.Split(strings.TrimSuffix(string(result), "\n"), "\n")
	if err != nil || len(lines) != 2 || strings.TrimSpace(lines[0]) != "" || strings.TrimSpace(lines[1]) != revision {
		return fmt.Errorf("checkout does not match the requested revision")
	}
	return nil
}

// Select the system Git directly so checkout and blob verification use the
// same installation regardless of the benchmark environment's search path.
func gitObjectOutput(ctx context.Context, tree string, args ...string) ([]byte, error) {
	return gitObjectCommand(ctx, tree, args...).Output()
}

func gitObjectCommand(ctx context.Context, tree string, args ...string) *exec.Cmd {
	var command *exec.Cmd
	if runtime.GOOS == "windows" {
		command = exec.CommandContext(ctx, `C:\Program Files\Git\cmd\git.exe`)
	} else {
		command = exec.CommandContext(ctx, "/usr/bin/git")
	}
	command.Dir = tree
	command.Args = append(command.Args, "--no-replace-objects")
	command.Args = append(command.Args, args...)
	command.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "LC_ALL=C"}
	return command
}
