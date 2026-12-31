package baseline

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	baselineutil "github.com/ben-ranford/lopper/internal/baseline"

	"github.com/ben-ranford/lopper/internal/report/model"
)

type SnapshotMetadata struct {
	Key                   string        `json:"key"`
	KeyType               string        `json:"keyType"`
	Label                 string        `json:"label,omitempty"`
	Commit                string        `json:"commit,omitempty"`
	CreatedAt             time.Time     `json:"createdAt"`
	BaselineSchemaVersion string        `json:"baselineSchemaVersion"`
	ReportSchemaVersion   string        `json:"reportSchemaVersion"`
	RepoIdentity          string        `json:"repoIdentity"`
	Summary               model.Summary `json:"summary"`
	File                  string        `json:"file"`
}

type StoreDiagnostic struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

type Catalog struct {
	Store       string             `json:"store"`
	Snapshots   []SnapshotMetadata `json:"snapshots"`
	Diagnostics []StoreDiagnostic  `json:"diagnostics"`
}

func List(dir string, limit int) (Catalog, error) {
	if limit <= 0 {
		return Catalog{}, fmt.Errorf("baseline list limit must be greater than zero")
	}
	catalog := Catalog{
		Store:       strings.TrimSpace(dir),
		Snapshots:   []SnapshotMetadata{},
		Diagnostics: []StoreDiagnostic{},
	}
	names, err := baselineutil.ListStoreEntries(dir)
	if err != nil {
		return Catalog{}, err
	}
	for _, name := range names {
		if !strings.EqualFold(filepath.Ext(name), ".json") {
			continue
		}
		data, readErr := baselineutil.ReadStoreEntry(dir, name, baselineutil.MaxSnapshotBytes)
		if readErr != nil {
			catalog.Diagnostics = append(catalog.Diagnostics, baselineDiagnostic(name, readErr))
			continue
		}
		metadata, decodeErr := decodeBaselineSnapshotMetadata(name, data)
		if decodeErr != nil {
			catalog.Diagnostics = append(catalog.Diagnostics, baselineDiagnostic(name, decodeErr))
			continue
		}
		catalog.Snapshots = append(catalog.Snapshots, metadata)
	}
	sort.Slice(catalog.Snapshots, func(i, j int) bool {
		left, right := catalog.Snapshots[i], catalog.Snapshots[j]
		if !left.CreatedAt.Equal(right.CreatedAt) {
			return left.CreatedAt.After(right.CreatedAt)
		}
		if left.Key != right.Key {
			return left.Key < right.Key
		}
		return left.File < right.File
	})
	if len(catalog.Snapshots) > limit {
		catalog.Snapshots = catalog.Snapshots[:limit]
	}
	return catalog, nil
}

func Inspect(dir, key string) (SnapshotMetadata, error) {
	trimmedKey := strings.TrimSpace(key)
	path := ResolveSnapshotPath(dir, trimmedKey)
	name := filepath.Base(path)
	data, err := baselineutil.ReadStoreEntry(dir, name, baselineutil.MaxSnapshotBytes)
	if err != nil {
		return SnapshotMetadata{}, err
	}
	metadata, err := decodeBaselineSnapshotMetadata(name, data)
	if err != nil {
		return SnapshotMetadata{}, err
	}
	if err := ValidateSnapshotKey(trimmedKey, metadata.Key); err != nil {
		return SnapshotMetadata{}, err
	}
	return metadata, nil
}

func decodeBaselineSnapshotMetadata(name string, data []byte) (SnapshotMetadata, error) {
	var snapshot Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return SnapshotMetadata{}, fmt.Errorf("decode baseline snapshot: %w", err)
	}
	if snapshot.BaselineSchemaVersion == "" {
		return SnapshotMetadata{}, fmt.Errorf("missing baseline schema version")
	}
	if snapshot.BaselineSchemaVersion != SnapshotSchemaVersion {
		return SnapshotMetadata{}, fmt.Errorf("unsupported baseline schema version: %s", snapshot.BaselineSchemaVersion)
	}
	key := strings.TrimSpace(snapshot.Key)
	if key == "" {
		return SnapshotMetadata{}, fmt.Errorf("missing baseline snapshot key")
	}
	if name != baselineutil.SnapshotFileName(key) && name != baselineutil.LegacySnapshotFileName(key) {
		return SnapshotMetadata{}, fmt.Errorf("snapshot filename does not match embedded key %q", key)
	}
	if snapshot.SavedAt.IsZero() {
		return SnapshotMetadata{}, fmt.Errorf("missing baseline creation time")
	}
	if strings.TrimSpace(snapshot.Report.SchemaVersion) == "" {
		return SnapshotMetadata{}, fmt.Errorf("missing baseline report schema version")
	}
	if snapshot.Report.GeneratedAt.IsZero() {
		return SnapshotMetadata{}, fmt.Errorf("missing baseline report generation time")
	}
	repoIdentity := strings.TrimSpace(snapshot.Report.RepoPath)
	if repoIdentity == "" {
		return SnapshotMetadata{}, fmt.Errorf("missing baseline repository identity")
	}
	reportData := normalizeSnapshotReport(snapshot.Report)
	summary := reportData.Summary
	if summary == nil {
		summary = &model.Summary{}
	}
	keyType, value := baselineKeyType(key)
	metadata := SnapshotMetadata{
		Key:                   key,
		KeyType:               keyType,
		CreatedAt:             snapshot.SavedAt.UTC(),
		BaselineSchemaVersion: snapshot.BaselineSchemaVersion,
		ReportSchemaVersion:   reportData.SchemaVersion,
		RepoIdentity:          repoIdentity,
		Summary:               *summary,
		File:                  name,
	}
	if keyType == "label" {
		metadata.Label = value
	}
	if keyType == "commit" {
		metadata.Commit = value
	}
	return metadata, nil
}

func baselineKeyType(key string) (string, string) {
	prefix, value, found := strings.Cut(key, ":")
	if found {
		switch strings.ToLower(strings.TrimSpace(prefix)) {
		case "label":
			return "label", strings.TrimSpace(value)
		case "commit":
			return "commit", strings.TrimSpace(value)
		}
	}
	return "custom", key
}

func baselineDiagnostic(name string, err error) StoreDiagnostic {
	return StoreDiagnostic{File: name, Error: err.Error()}
}
