package report

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestLopperReportStartupQualification(t *testing.T) {
	observations := map[string]any{}
	for _, group := range []map[string]any{LopperQualificationScoring(), LopperQualificationIdentity()} {
		for key, value := range group {
			observations[key] = value
		}
	}
	rendered, err := LopperQualificationRender()
	if err != nil {
		t.Fatal(err)
	}
	baseline, callbacks, err := LopperQualificationBaseline()
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range []map[string]any{rendered, baseline} {
		for key, value := range group {
			observations[key] = value
		}
	}

	fixtureCases := make([][]string, 0, len(sharedIdentityNormalizationCases))
	for _, row := range sharedIdentityNormalizationCases {
		fixtureCases = append(fixtureCases, []string{row.name, row.input, row.wantCanonical, row.wantVersionless, row.wantVersion})
	}
	observations["sharedIdentityNormalizationCases"] = fixtureCases

	sentinels := lopperQualificationSentinels(t)
	table, err := NewFormatter().Format(largeTableFixture(), FormatTable)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"initializers": observations,
		"callbacks":    callbacks,
		"sentinels":    sentinels,
		"largeTable":   fmt.Sprintf("%x", sha256.Sum256([]byte(table))),
	})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("LOPPER_REPORT_STARTUP %s\n", payload)
}

func lopperQualificationSentinels(t *testing.T) map[string]string {
	t.Helper()
	sentinels := []struct {
		name          string
		facade, owner error
	}{
		{"ErrBaselineMissing", ErrBaselineMissing, ErrBaselineMissing},
		{"ErrBaselineAmbiguousIdentityBridge", ErrBaselineAmbiguousIdentityBridge, ErrBaselineAmbiguousIdentityBridge},
		{"ErrBaselineAlreadyExists", ErrBaselineAlreadyExists, ErrBaselineAlreadyExists},
		{"ErrBaselineKeyMismatch", ErrBaselineKeyMismatch, ErrBaselineKeyMismatch},
		{"ErrIncompleteUsageCoverage", ErrIncompleteUsageCoverage, ErrIncompleteUsageCoverage},
		{"ErrUnknownFormat", ErrUnknownFormat, ErrUnknownFormat},
	}
	messages := map[string]string{}
	for i, sentinel := range sentinels {
		if sentinel.facade == nil || sentinel.facade != sentinel.owner {
			t.Fatalf("%s does not identify its owning sentinel", sentinel.name)
		}
		if sentinel.facade == errors.New(sentinel.facade.Error()) {
			t.Fatalf("%s has the identity of a new error with the same message", sentinel.name)
		}
		for _, earlier := range sentinels[:i] {
			if sentinel.facade == earlier.facade {
				t.Fatalf("%s and %s have the same identity", sentinel.name, earlier.name)
			}
		}
		messages[sentinel.name] = sentinel.facade.Error()
	}
	return messages
}
