package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/ben-ranford/lopper/internal/benchinit"
)

type moveProof struct {
	Schema, PlanSHA256, Package, Selection   string
	BaseRevision, HeadRevision               string
	BaseGraphSHA256, HeadGraphSHA256         string
	BaseInventorySHA256, HeadInventorySHA256 string
	BaseChanged, HeadChanged                 []string
	RetainedBasicStorage                     []benchinit.StorageIdentity
	TypedInitializers                        benchinit.Comparison
	BaseAliases, HeadAliases                 []benchinit.SourcePair
	HarnessSources                           harnessSourceDigests
	BaseModuleSources, HeadModuleSources     moduleProvenance
	GeneratedStartup                         benchinit.GeneratedStartup
	FunctionStorage                          *benchinit.FunctionStorageProof
}

func proveMoveContext(ctx context.Context, plan movePlan, digest string, before, after *compilerSide) (moveProof, error) {
	if before.input.revision == after.input.revision || !sameToolchain(before.inventory, after.inventory) {
		return moveProof{}, fmt.Errorf("distinct revisions and matching compiler environments are required")
	}
	if err := verifyLinkerAssignments(before.inventory.LinkerFlags, plan); err != nil {
		return moveProof{}, err
	}
	root := plan.Package + ".test"
	left, right, err := changedPackages(before, after, root, plan)
	if err != nil {
		return moveProof{}, err
	}
	storage, identities, err := retainedBasicStorage(ctx, before, after, left)
	if err != nil {
		return moveProof{}, err
	}
	base, err := prepareSide(ctx, before, left, plan, true, storage)
	if err != nil {
		return moveProof{}, fmt.Errorf("base changed packages: %w", err)
	}
	head, err := prepareSide(ctx, after, right, plan, false, storage)
	if err != nil {
		return moveProof{}, fmt.Errorf("head changed packages: %w", err)
	}
	forms, err := benchinit.CompareForms(base, head, plan.Initializers, plan.Moves)
	if err != nil {
		return moveProof{}, err
	}
	if err := verifySymbolMoves(plan.Moves, forms.FunctionBodies); err != nil {
		return moveProof{}, err
	}
	baseAliases, err := verifyAliases(base, plan.BaseAliases)
	if err != nil {
		return moveProof{}, err
	}
	headAliases, err := verifyAliases(head, plan.HeadAliases)
	if err != nil {
		return moveProof{}, err
	}
	harness, err := verifyHarnessSources(ctx, plan.HarnessSources, before, after)
	if err != nil {
		return moveProof{}, err
	}
	generated, err := verifyGenerated(ctx, root, before, after)
	if err != nil {
		return moveProof{}, err
	}
	if err := verifyLinknameSources(before, after); err != nil {
		return moveProof{}, fmt.Errorf("base linked sources: %w", err)
	}
	if err := verifyLinknameSources(after, before); err != nil {
		return moveProof{}, fmt.Errorf("head linked sources: %w", err)
	}
	callbacks, err := verifyFunctionStorage(ctx, forms, root, before, after, plan.NativeInputs)
	if err != nil {
		return moveProof{}, err
	}
	return moveProof{
		Schema: "benchmark-typed-initializer-proof-v1", PlanSHA256: digest,
		Package: plan.Package, Selection: plan.Selection,
		BaseRevision: before.input.revision, HeadRevision: after.input.revision,
		BaseGraphSHA256: before.input.graph.digest, HeadGraphSHA256: after.input.graph.digest,
		BaseInventorySHA256: before.input.inventory.digest, HeadInventorySHA256: after.input.inventory.digest,
		BaseChanged: left, HeadChanged: right, RetainedBasicStorage: identities, TypedInitializers: forms, BaseAliases: baseAliases, HeadAliases: headAliases,
		HarnessSources: harness, GeneratedStartup: generated, FunctionStorage: callbacks,
		BaseModuleSources: before.modules, HeadModuleSources: after.modules,
	}, nil
}

func changedPackages(before, after *compilerSide, root string, plan movePlan) ([]string, []string, error) {
	left, err := changedTypedPackages(before, after, root)
	if err != nil {
		return nil, nil, err
	}
	right, err := changedTypedPackages(after, before, root)
	if err != nil {
		return nil, nil, err
	}
	if !sameSet(left, plan.BaseChanged) || !sameSet(right, plan.HeadChanged) {
		return nil, nil, fmt.Errorf("reviewed changed package inventory differs from linked inputs: base=%v head=%v", left, right)
	}
	if !slices.Equal(retainedInitializationOrder(before, after, root), retainedInitializationOrder(after, before, root)) {
		return nil, nil, fmt.Errorf("retained package initialization order differs")
	}
	return left, right, nil
}

func retainedInitializationOrder(side, other *compilerSide, generated string) []string {
	var order []string
	for _, pkg := range side.inventory.Packages {
		if pkg.Variant == generated {
			continue
		}
		if previous, ok := other.variants[pkg.Variant]; ok && recordsEqual(pkg, previous) {
			order = append(order, pkg.Variant)
		}
	}
	return order
}

func prepareSide(ctx context.Context, side *compilerSide, changed []string, plan movePlan, base bool, storage map[benchinit.Symbol]string) ([]*benchinit.Package, error) {
	packages := make([]*benchinit.Package, 0, len(changed))
	for _, variant := range changed {
		loaded, err := side.loadPackage(ctx, variant)
		if err != nil {
			return nil, err
		}
		packages = append(packages, loaded)
	}
	aliases := plan.HeadAliases
	if base {
		aliases = plan.BaseAliases
	}
	covered, err := coveredSymbols(plan.Initializers, aliases, base)
	if err != nil {
		return nil, err
	}
	if err := benchinit.VerifyCoverageWithStorage(packages, covered, storage); err != nil {
		return nil, err
	}
	for _, pair := range plan.Moves {
		id := sideSymbol(pair, base)
		if side.checked[id.Package] != nil {
			continue
		}
		variant, ok := side.byCompiler[id.Package]
		if !ok {
			return nil, fmt.Errorf("reviewed reference move %s has no linked package", id.String())
		}
		loaded, err := side.loadPackage(ctx, variant)
		if err != nil {
			return nil, err
		}
		packages = append(packages, loaded)
	}
	return packages, nil
}

func sideSymbol(pair benchinit.Pair, base bool) benchinit.Symbol {
	if base {
		return pair.Before
	}
	return pair.After
}

func coveredSymbols(pairs []benchinit.Pair, aliases []alias, base bool) ([]benchinit.Symbol, error) {
	covered := make([]benchinit.Symbol, 0, len(pairs)+len(aliases))
	compared := make(map[benchinit.Symbol]bool)
	for _, pair := range pairs {
		symbol := sideSymbol(pair, base)
		covered = append(covered, symbol)
		compared[symbol] = true
	}
	for _, alias := range aliases {
		if !compared[alias.Target] {
			return nil, fmt.Errorf("alias target %s lacks a paired initializer", alias.Target.String())
		}
		covered = append(covered, alias.Alias)
	}
	return covered, nil
}

func verifySymbolMoves(moves []benchinit.Pair, callbacks []benchinit.SourcePair) error {
	proven := make(map[benchinit.Pair]bool, len(callbacks))
	for _, row := range callbacks {
		proven[row.Symbols] = true
	}
	for _, move := range moves {
		if !proven[move] {
			return fmt.Errorf("duplicate or unused reviewed callback mapping %s -> %s", move.Before.String(), move.After.String())
		}
		delete(proven, move)
	}
	if len(proven) != 0 {
		return fmt.Errorf("reviewed plan omits %d callback mapping(s)", len(proven))
	}
	return nil
}

func verifyAliases(packages []*benchinit.Package, aliases []alias) ([]benchinit.SourcePair, error) {
	result := make([]benchinit.SourcePair, 0, len(aliases))
	for _, alias := range aliases {
		proof, err := benchinit.VerifyAlias(packages, alias.Alias, alias.Target)
		if err != nil {
			return nil, err
		}
		result = append(result, proof)
	}
	return result, nil
}

func verifyGenerated(ctx context.Context, root string, before, after *compilerSide) (benchinit.GeneratedStartup, error) {
	left, err := before.loadPackage(ctx, root)
	if err != nil {
		return benchinit.GeneratedStartup{}, err
	}
	right, err := after.loadPackage(ctx, root)
	if err != nil {
		return benchinit.GeneratedStartup{}, err
	}
	return benchinit.VerifyGeneratedStartup(left, right)
}

func verifyFunctionStorage(ctx context.Context, forms benchinit.Comparison, root string, before, after *compilerSide, audits map[string]nativeInputAudit) (*benchinit.FunctionStorageProof, error) {
	if len(forms.FunctionBodies) == 0 {
		return nil, nil
	}
	if err := before.verifyNativeInputs(audits); err != nil {
		return nil, fmt.Errorf("base native inputs: %w", err)
	}
	if err := after.verifyNativeInputs(audits); err != nil {
		return nil, fmt.Errorf("head native inputs: %w", err)
	}
	left, err := before.startupGraph(ctx, root, forms, true)
	if err != nil {
		return nil, err
	}
	right, err := after.startupGraph(ctx, root, forms, false)
	if err != nil {
		return nil, err
	}
	evidence, err := benchinit.ProveFunctionStorage(forms, left, right)
	if err != nil {
		return nil, err
	}
	return &evidence, nil
}

func (cs *compilerSide) startupGraph(ctx context.Context, root string, forms benchinit.Comparison, base bool) (benchinit.StartupGraph, error) {
	reverse := make(map[string][]string)
	var todo []string
	for _, row := range forms.FunctionBodies {
		todo = append(todo, cs.byCompiler[sideSymbol(row.Symbols, base).Package])
	}
	for id, pkg := range cs.variants {
		// The bound inventory already lists resolved compiler variants.
		for _, imported := range pkg.Imports {
			reverse[imported] = append(reverse[imported], id)
		}
	}
	seen := make(map[string]bool)
	for len(todo) > 0 {
		id := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, err := cs.loadPackage(ctx, id); err != nil {
			return benchinit.StartupGraph{}, err
		}
		todo = append(todo, reverse[id]...)
	}
	graph := benchinit.StartupGraph{Root: root}
	for _, pkg := range cs.inventory.Packages {
		entry := benchinit.StartupPackage{Path: pkg.CompilerPath, Checked: cs.checked[pkg.CompilerPath]}
		for _, imported := range pkg.Imports {
			entry.Imports = append(entry.Imports, compilerPath(imported))
		}
		graph.Packages = append(graph.Packages, entry)
	}
	return graph, nil
}
