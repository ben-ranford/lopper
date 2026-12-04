package baseline

import (
	"fmt"
	"reflect"
	"runtime"
)

func LopperQualificationBaseline() (map[string]any, map[string]string, error) {
	store := baselineSnapshots
	callbacks := map[string]string{}
	for _, callback := range []struct {
		name           string
		active, target any
	}{
		{"Repair", store.Repair, repairSnapshotReport},
		{"Normalize", store.Normalize, normalizeSnapshotReport},
		{"UnsupportedSchema", store.UnsupportedSchema, unsupportedBaselineSnapshotSchemaError},
		{"ValidateKey", store.ValidateKey, ValidateSnapshotKey},
	} {
		active := runtime.FuncForPC(reflect.ValueOf(callback.active).Pointer())
		target := runtime.FuncForPC(reflect.ValueOf(callback.target).Pointer())
		if active == nil || target == nil || active.Name() != target.Name() {
			return nil, nil, fmt.Errorf("snapshot store %s points to an unexpected function", callback.name)
		}
		callbacks[callback.name] = active.Name()
	}
	if store.ExistsErr != ErrAlreadyExists {
		return nil, nil, fmt.Errorf("snapshot store uses an unexpected existing-snapshot error")
	}
	return map[string]any{
		"ErrBaselineMissing":                 ErrMissing.Error(),
		"ErrBaselineAmbiguousIdentityBridge": ErrAmbiguousIdentityBridge.Error(),
		"ErrBaselineAlreadyExists":           ErrAlreadyExists.Error(),
		"ErrBaselineKeyMismatch":             ErrKeyMismatch.Error(),
		"ErrIncompleteUsageCoverage":         ErrIncompleteUsageCoverage.Error(),
		"baselineSnapshots":                  store.ExistsErr.Error(),
	}, callbacks, nil
}
