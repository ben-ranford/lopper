package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/ben-ranford/lopper/internal/safeio"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/zip"
)

// Module files come from the committed snapshot. Downloads are the exact
// go.sum records used to authenticate the private cache, in filesystem order.
type moduleProvenance struct {
	GoModSHA256, GoSumSHA256 string
	Downloads                []string
}

type revisionModuleInputs struct {
	provenance moduleProvenance
	allowed    map[string]bool
}

func revisionModules(tree string) (revisionModuleInputs, error) {
	var result revisionModuleInputs
	name := filepath.Join(tree, "go.mod")
	data, err := safeio.ReadRegularFileLimit(name, zip.MaxGoMod)
	if err != nil {
		return result, err
	}
	file, err := modfile.Parse(name, data, nil)
	if err != nil {
		return result, err
	}
	for _, replacement := range file.Replace {
		if replacement.New.Version == "" && !filepath.IsLocal(replacement.New.Path) {
			return result, fmt.Errorf("module replacement is outside the revision")
		}
	}
	result.provenance.GoModSHA256 = sha256Digest(data)
	result.allowed = make(map[string]bool)
	sums, err := safeio.ReadRegularFileLimit(filepath.Join(tree, "go.sum"), maxRevisionSnapshot)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.provenance.GoSumSHA256 = sha256Digest(sums)
	for line := range strings.Lines(string(sums)) {
		result.allowed[strings.Join(strings.Fields(line), " ")] = true
	}
	return result, nil
}

// Only the download directory is used as a file proxy. The Go command must
// extract modules into an empty cache and cannot reuse unpacked caller files.
// Honor the inventory caller’s Go configuration only to locate that file proxy.
func cachedModuleProxy(ctx context.Context, goCommand generatedGoCommand, scratch string) (string, error) {
	cmd, err := newGeneratedGoProcess(ctx, goCommand.bin, goCommand.digest)
	if err != nil {
		return "", err
	}
	cmd.Dir = scratch
	cmd.Args = append(cmd.Args, "env", "GOMODCACHE")
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GOCACHEPROG=", "GOPROXY=off")
	raw, err := boundedCommandOutput(cmd, 1<<16)
	if err != nil {
		return "", fmt.Errorf("find local module archive cache: %w", err)
	}
	cache := strings.TrimSpace(string(raw))
	if !filepath.IsAbs(cache) || strings.HasPrefix(filepath.ToSlash(cache), "//") {
		return "", fmt.Errorf("local module archive cache must have an absolute local path")
	}
	path := filepath.ToSlash(filepath.Join(cache, "cache", "download"))
	return (&url.URL{Scheme: "file", Path: "/" + strings.TrimLeft(path, "/")}).String(), nil
}

func (inputs revisionModuleInputs) verifyDownloads(cache string) (moduleProvenance, error) {
	result := inputs.provenance
	directory := filepath.Join(cache, "cache", "download")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return moduleProvenance{}, err
	}
	err := fs.WalkDir(os.DirFS(directory), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		suffix := filepath.Ext(name)
		if suffix != ".mod" && suffix != ".zip" {
			return nil
		}
		prefix, version, ok := strings.Cut(strings.TrimSuffix(name, suffix), "/@v/")
		if !ok {
			return fmt.Errorf("unexpected module archive name %q", name)
		}
		path, err := module.UnescapePath(prefix)
		if err != nil {
			return err
		}
		version, err = module.UnescapeVersion(version)
		if err != nil {
			return err
		}
		filename := filepath.Join(directory, filepath.FromSlash(name))
		var checksum string
		if suffix == ".zip" {
			checksum, err = dirhash.HashZip(filename, dirhash.Hash1)
		} else {
			checksum, err = moduleFileSum(filename)
			version += "/go.mod"
		}
		if err != nil {
			return err
		}
		record := path + " " + version + " " + checksum
		if !inputs.allowed[record] {
			return fmt.Errorf("module input %s %s is not authenticated by the committed go.sum", path, version)
		}
		result.Downloads = append(result.Downloads, record)
		return nil
	})
	return result, err
}

func moduleFileSum(filename string) (string, error) {
	data, err := safeio.ReadRegularFileLimit(filename, zip.MaxGoMod)
	if err != nil {
		return "", err
	}
	return dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	})
}
