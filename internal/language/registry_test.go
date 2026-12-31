package language

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/ben-ranford/lopper/internal/report"
)

const (
	registerJSErrFmt      = "register js-ts: %v"
	registerPythonErrFmt  = "register python: %v"
	registerAdapterErrFmt = "register adapter: %v"
)

type testAdapter struct {
	id        string
	aliases   []string
	detection Detection
	detectErr error
}

type simpleDetector struct {
	matched bool
	err     error
}

func (d *simpleDetector) Detect(context.Context, string) (bool, error) {
	return d.matched, d.err
}

func (a *testAdapter) ID() string {
	return a.id
}

func (a *testAdapter) Aliases() []string {
	return a.aliases
}

func (a *testAdapter) Detect(ctx context.Context, repoPath string) (bool, error) {
	if a.detectErr != nil {
		return false, a.detectErr
	}
	return a.detection.Matched, nil
}

func (a *testAdapter) DetectWithConfidence(ctx context.Context, repoPath string) (Detection, error) {
	if a.detectErr != nil {
		return Detection{}, a.detectErr
	}
	return a.detection, nil
}

func (a *testAdapter) Analyse(ctx context.Context, req Request) (report.Result, error) {
	return report.Report{}, nil
}

func registryWithTestAdapters(t *testing.T, adapters ...*testAdapter) *Registry {
	t.Helper()
	registry := NewRegistry()
	for _, adapter := range adapters {
		if err := registry.Register(adapter); err != nil {
			t.Fatalf("register %s: %v", adapter.id, err)
		}
	}
	return registry
}

func registryForResolve(t *testing.T, js, python Detection) *Registry {
	t.Helper()
	return registryWithTestAdapters(t, &testAdapter{id: "js-ts", detection: js}, &testAdapter{id: "python", detection: python})
}

func requireResolvedAdapterID(t *testing.T, registry *Registry, mode, want string) {
	t.Helper()
	candidates, err := registry.Resolve(context.Background(), ".", mode)
	if err != nil {
		t.Fatalf("resolve %v: %v", mode, err)
	}
	if len(candidates) != 1 {
		t.Fatalf("expected one candidate, got %d", len(candidates))
	}
	if candidates[0].Adapter.ID() != want {
		t.Fatalf("expected %s adapter, got %q", want, candidates[0].Adapter.ID())
	}
}

func TestResolveAutoSelectsHighestConfidence(t *testing.T) {
	registry := registryForResolve(t, Detection{Matched: true, Confidence: 70}, Detection{Matched: true, Confidence: 85})
	requireResolvedAdapterID(t, registry, Auto, "python")
}

func TestResolveAllReturnsMatches(t *testing.T) {
	registry := registryForResolve(t, Detection{Matched: true, Confidence: 70}, Detection{Matched: false, Confidence: 0})
	requireResolvedAdapterID(t, registry, All, "js-ts")
}

func TestResolveAutoTieReturnsError(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(&testAdapter{id: "js-ts", detection: Detection{Matched: true, Confidence: 80}}); err != nil {
		t.Fatalf(registerJSErrFmt, err)
	}
	if err := registry.Register(&testAdapter{id: "python", detection: Detection{Matched: true, Confidence: 80}}); err != nil {
		t.Fatalf(registerPythonErrFmt, err)
	}

	_, err := registry.Resolve(context.Background(), ".", Auto)
	if err == nil {
		t.Fatalf("expected tie error, got nil")
	}
	if !errors.Is(err, ErrMultipleLanguages) {
		t.Fatalf("expected ErrMultipleLanguages, got %v", err)
	}
}

func TestRegisterValidationAndIDs(t *testing.T) {
	registry := NewRegistry()
	if (*Registry)(nil).Register(&testAdapter{id: "nil", detection: Detection{Matched: true}}) == nil {
		t.Fatalf("expected nil registry register error")
	}
	if registry.Register(nil) == nil {
		t.Fatalf("expected nil adapter error")
	}
	if registry.Register(&testAdapter{id: " ", detection: Detection{Matched: true}}) == nil {
		t.Fatalf("expected empty adapter id error")
	}
	if err := registry.Register(&testAdapter{id: "js-ts", aliases: []string{"js"}, detection: Detection{Matched: true}}); err != nil {
		t.Fatalf(registerJSErrFmt, err)
	}
	if registry.Register(&testAdapter{id: "other", aliases: []string{"js"}, detection: Detection{Matched: true}}) == nil {
		t.Fatalf("expected duplicate alias registration error")
	}

	ids := registry.IDs()
	if !slices.Equal(ids, []string{"js-ts"}) {
		t.Fatalf("unexpected registry IDs: %#v", ids)
	}

	metadata := registry.Metadata()
	if len(metadata) != 1 {
		t.Fatalf("expected one metadata entry, got %#v", metadata)
	}
	if metadata[0].ID != "js-ts" || !slices.Equal(metadata[0].Aliases, []string{"js"}) {
		t.Fatalf("unexpected metadata: %#v", metadata)
	}
	metadata[0].Aliases[0] = "mutated"
	if got := registry.Metadata()[0].Aliases; !slices.Equal(got, []string{"js"}) {
		t.Fatalf("expected metadata aliases to be copied, got %#v", got)
	}

	noAliasRegistry := registryWithTestAdapters(t, &testAdapter{id: "go", detection: Detection{Matched: true}})
	noAliasMetadata := noAliasRegistry.Metadata()
	if len(noAliasMetadata) != 1 || len(noAliasMetadata[0].Aliases) != 0 {
		t.Fatalf("expected no-alias metadata, got %#v", noAliasMetadata)
	}
}

func TestSelectAndResolveErrors(t *testing.T) {
	registry := NewRegistry()
	if _, err := (*Registry)(nil).Resolve(context.Background(), ".", Auto); err == nil {
		t.Fatalf("expected nil registry resolve error")
	}
	if _, err := registry.Resolve(context.Background(), ".", Auto); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("expected ErrNoMatch, got %v", err)
	}
	if _, err := registry.Select(context.Background(), ".", Auto); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("expected select ErrNoMatch, got %v", err)
	}

	if err := registry.Register(&testAdapter{id: "js-ts", detection: Detection{Matched: true, Confidence: 10}}); err != nil {
		t.Fatalf(registerJSErrFmt, err)
	}
	if _, err := registry.Resolve(context.Background(), ".", "unknown"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("expected ErrUnknown, got %v", err)
	}
	adapter, err := registry.Select(context.Background(), ".", "js-ts")
	if err != nil {
		t.Fatalf("select explicit: %v", err)
	}
	if adapter.ID() != "js-ts" {
		t.Fatalf("unexpected selected adapter: %q", adapter.ID())
	}
}

func TestResolveKeepsIncompleteDetectionSeparateFromConfirmedMatches(t *testing.T) {
	registry := registryWithTestAdapters(t,
		&testAdapter{id: "swift", detection: Detection{Incomplete: true}},
		&testAdapter{id: "other", detection: Detection{Incomplete: true}},
	)
	ctx := t.Context()
	for _, mode := range []string{Auto, All} {
		_, err := registry.Resolve(ctx, ".", mode)
		if !errors.Is(err, ErrNoMatch) || err.Error() != "no language adapter matched (incomplete source discovery: other, swift)" {
			t.Fatalf("resolve %s = %v, want sorted incomplete evidence", mode, err)
		}
	}
	explicit, err := registry.Resolve(ctx, ".", "swift")
	if err != nil || len(explicit) != 1 || !explicit[0].Detection.Incomplete {
		t.Fatalf("explicit result = %#v, %v, want incomplete status retained", explicit, err)
	}
	if err := registry.Register(&testAdapter{id: "python", detection: Detection{Matched: true, Confidence: 50}}); err != nil {
		t.Fatal(err)
	}
	matches, err := registry.Resolve(ctx, ".", Auto)
	if err != nil || len(matches) != 1 || matches[0].Adapter.ID() != "python" {
		t.Fatalf("auto selection = %#v, %v, want confirmed Python adapter", matches, err)
	}
}

func TestResolveAdapterErrorBubbles(t *testing.T) {
	registry := NewRegistry()
	expected := errors.New("detect failed")
	if err := registry.Register(&testAdapter{id: "broken", detection: Detection{Matched: true}, detectErr: expected}); err != nil {
		t.Fatalf("register broken: %v", err)
	}
	if _, err := registry.Resolve(context.Background(), ".", "broken"); !errors.Is(err, expected) {
		t.Fatalf("expected detect error, got %v", err)
	}
}

func TestNormalizeDetectionAndClamp(t *testing.T) {
	detection := normalizeDetection(".", Detection{Matched: true, Confidence: 0})
	if detection.Confidence != 1 {
		t.Fatalf("expected matched detection confidence normalization to 1, got %d", detection.Confidence)
	}
	if len(detection.Roots) != 1 {
		t.Fatalf("expected default root assignment, got %#v", detection.Roots)
	}
	if clampConfidence(-1) != 0 || clampConfidence(101) != 100 || clampConfidence(42) != 42 {
		t.Fatalf("unexpected clampConfidence behavior")
	}
}

func TestDetectAdapterFallbackPath(t *testing.T) {
	detection, err := detectAdapter(context.Background(), &simpleDetector{matched: true}, ".")
	if err != nil {
		t.Fatalf("detect adapter fallback: %v", err)
	}
	if !detection.Matched || detection.Confidence != 60 {
		t.Fatalf("unexpected fallback detection: %#v", detection)
	}
	if _, err := detectAdapter(context.Background(), &simpleDetector{err: errors.New("boom")}, "."); err == nil {
		t.Fatalf("expected detect error from fallback adapter")
	}
}

func TestResolveAllNoMatchAndIDsNilRegistry(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(&testAdapter{id: "python", detection: Detection{Matched: false}}); err != nil {
		t.Fatalf(registerAdapterErrFmt, err)
	}
	if _, err := registry.Resolve(context.Background(), ".", All); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("expected ErrNoMatch for all-mode no match, got %v", err)
	}

	if ids := (*Registry)(nil).IDs(); len(ids) != 0 {
		t.Fatalf("expected nil IDs for nil registry, got %#v", ids)
	}
	if metadata := (*Registry)(nil).Metadata(); len(metadata) != 0 {
		t.Fatalf("expected nil metadata for nil registry, got %#v", metadata)
	}
	if _, err := (*Registry)(nil).Select(context.Background(), ".", Auto); err == nil {
		t.Fatalf("expected nil registry select error")
	}
}

func TestResolveExplicitUnmatchedDetectionFallsBackToForcedMatch(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(&testAdapter{
		id:        "python",
		detection: Detection{Matched: false, Confidence: 0, Roots: nil},
	}); err != nil {
		t.Fatalf(registerAdapterErrFmt, err)
	}

	candidates, err := registry.Resolve(context.Background(), ".", "python")
	if err != nil {
		t.Fatalf("resolve explicit adapter: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("expected one candidate, got %d", len(candidates))
	}
	if !candidates[0].Detection.Matched {
		t.Fatalf("expected fallback matched detection")
	}
	if candidates[0].Detection.Confidence != 100 {
		t.Fatalf("expected forced confidence 100, got %d", candidates[0].Detection.Confidence)
	}
	if len(candidates[0].Detection.Roots) == 0 {
		t.Fatalf("expected fallback roots to be populated")
	}
}

func TestNormalizeDetectionFallsBackToRawRootWhenAbsFails(t *testing.T) {
	previous := absPath
	absPath = func(string) (string, error) {
		return "", errors.New("abs failed")
	}
	t.Cleanup(func() {
		absPath = previous
	})

	detection := normalizeDetection("relative-root", Detection{Matched: true})
	if !slices.Equal(detection.Roots, []string{"relative-root"}) {
		t.Fatalf("expected raw repo path root, got %#v", detection.Roots)
	}
}

func TestResolveAllAndAutoDetectErrorBranches(t *testing.T) {
	expected := errors.New("detect failed")

	registry := NewRegistry()
	if err := registry.Register(&testAdapter{id: "broken", detection: Detection{Matched: true}, detectErr: expected}); err != nil {
		t.Fatalf("register broken adapter: %v", err)
	}
	if _, err := registry.Resolve(context.Background(), ".", All); !errors.Is(err, expected) {
		t.Fatalf("expected detect error in all-mode resolve, got %v", err)
	}

	registry = NewRegistry()
	if err := registry.Register(&testAdapter{id: "ok", detection: Detection{Matched: true, Confidence: 90}}); err != nil {
		t.Fatalf("register ok adapter: %v", err)
	}
	if err := registry.Register(&testAdapter{id: "broken-auto", detection: Detection{Matched: true, Confidence: 80}, detectErr: expected}); err != nil {
		t.Fatalf("register broken adapter: %v", err)
	}
	if _, err := registry.Resolve(context.Background(), ".", Auto); !errors.Is(err, expected) {
		t.Fatalf("expected detect error in auto-mode resolve, got %v", err)
	}
}

func TestDetectMatchesAndFallbackDetectorBranches(t *testing.T) {
	registry := NewRegistry()
	adapter := &testAdapter{
		id:      "js-ts",
		aliases: []string{"js"},
		detection: Detection{
			Matched:    true,
			Confidence: 50,
		},
	}
	if err := registry.Register(adapter); err != nil {
		t.Fatalf(registerAdapterErrFmt, err)
	}

	// Same adapter appears under both id and alias; detectMatches should de-dupe by adapter ID.
	matches, err := registry.detectMatches(context.Background(), ".", nil)
	if err != nil {
		t.Fatalf("detect matches: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected de-duped matches, got %#v", matches)
	}

	detection, err := detectAdapter(context.Background(), &simpleDetector{matched: false}, ".")
	if err != nil {
		t.Fatalf("detect adapter fallback unmatched: %v", err)
	}
	if detection.Matched {
		t.Fatalf("expected unmatched fallback detection")
	}
}

func TestNormalizeDetectionFallbackToRepoPathOnAbsError(t *testing.T) {
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Fatalf("restore wd %s: %v", originalWD, err)
		}
	})

	deadDir := t.TempDir()
	if err := os.Chdir(deadDir); err != nil {
		t.Fatalf("chdir deadDir: %v", err)
	}
	if err := os.RemoveAll(deadDir); err != nil {
		t.Fatalf("remove deadDir: %v", err)
	}

	detection := normalizeDetection(".", Detection{Matched: true})
	if len(detection.Roots) == 0 {
		t.Fatalf("expected roots to be set")
	}
}

func TestResolveAutoSingleMatchBranch(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(&testAdapter{id: "js-ts", detection: Detection{Matched: true, Confidence: 60}}); err != nil {
		t.Fatalf(registerAdapterErrFmt, err)
	}
	candidates, err := registry.resolveAuto(context.Background(), ".", nil)
	if err != nil {
		t.Fatalf("resolve auto with single match: %v", err)
	}
	if len(candidates) != 1 || candidates[0].Adapter.ID() != "js-ts" {
		t.Fatalf("expected one js-ts candidate, got %#v", candidates)
	}
}

func TestResolveWithFilterRespectsAutoAllAndExplicitModes(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(&testAdapter{id: "powershell", detection: Detection{Matched: true, Confidence: 95}}); err != nil {
		t.Fatalf("register powershell: %v", err)
	}
	if err := registry.Register(&testAdapter{id: "js-ts", detection: Detection{Matched: true, Confidence: 75}}); err != nil {
		t.Fatalf(registerJSErrFmt, err)
	}
	filter := func(adapter Adapter) bool {
		return adapter.ID() != "powershell"
	}

	autoCandidates, err := registry.ResolveWithFilter(context.Background(), ".", Auto, filter)
	if err != nil {
		t.Fatalf("resolve auto with filter: %v", err)
	}
	if len(autoCandidates) != 1 || autoCandidates[0].Adapter.ID() != "js-ts" {
		t.Fatalf("expected js-ts auto candidate when powershell is filtered, got %#v", autoCandidates)
	}

	allCandidates, err := registry.ResolveWithFilter(context.Background(), ".", All, filter)
	if err != nil {
		t.Fatalf("resolve all with filter: %v", err)
	}
	if len(allCandidates) != 1 || allCandidates[0].Adapter.ID() != "js-ts" {
		t.Fatalf("expected js-ts all candidate when powershell is filtered, got %#v", allCandidates)
	}

	if _, err := registry.ResolveWithFilter(context.Background(), ".", "powershell", filter); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("expected explicit filtered adapter to return ErrNoMatch, got %v", err)
	}
}

func TestAdapterAllowedHandlesNilsAndFilterOutcomes(t *testing.T) {
	if adapterAllowed(nil, nil) {
		t.Fatalf("expected nil adapter to be disallowed")
	}
	adapter := &testAdapter{id: "js-ts", detection: Detection{Matched: true}}
	if !adapterAllowed(adapter, nil) {
		t.Fatalf("expected adapter to be allowed without filter")
	}
	if adapterAllowed(adapter, func(Adapter) bool { return false }) {
		t.Fatalf("expected filter to disallow adapter")
	}
}
