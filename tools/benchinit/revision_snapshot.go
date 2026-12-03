package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const maxRevisionSnapshot = 64 << 20

type snapshotBlob struct {
	name, id string
	size     int
}

// Read Git objects directly to avoid checkout filters and untracked files.
// Size is checked from the object inventory before the batch read.
func writeRevisionSnapshot(ctx context.Context, input sideInput, destination string) error {
	if !objectID.MatchString(input.revision) {
		return fmt.Errorf("full Git object identity is required")
	}
	tree, err := boundedCommandOutput(gitObjectCommand(ctx, input.tree, "ls-tree", "-r", "-l", "-z", input.revision), 1<<20)
	if err != nil {
		return err
	}
	blobs, ids, err := readSnapshotTree(string(tree))
	if err != nil {
		return err
	}
	cmd := gitObjectCommand(ctx, input.tree, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(ids)
	data, err := boundedCommandOutput(cmd, maxRevisionSnapshot)
	if err != nil {
		return err
	}
	return unpackSnapshot(blobs, data, destination)
}

func readSnapshotTree(tree string) ([]snapshotBlob, string, error) {
	var blobs []snapshotBlob
	var ids strings.Builder
	var total int
	for entry := range strings.SplitSeq(strings.TrimSuffix(tree, "\x00"), "\x00") {
		header, name, found := strings.Cut(entry, "\t")
		fields := strings.Fields(header)
		if !found || len(fields) != 4 || fields[1] != "blob" || !objectID.MatchString(fields[2]) ||
			(fields[0] != "100644" && fields[0] != "100755") {
			return nil, "", fmt.Errorf("unsupported Git tree entry for %q", name)
		}
		local, err := filepath.Localize(name)
		if err != nil || local == "." {
			return nil, "", fmt.Errorf("invalid Git snapshot path %q", name)
		}
		size, err := strconv.Atoi(fields[3])
		framing := len(fields[2]) + len(fields[3]) + len(" blob \n\n")
		if err != nil || size < 0 || size > maxRevisionSnapshot-total-framing {
			return nil, "", fmt.Errorf("Git snapshot exceeds supported size")
		}
		total += size + framing
		blobs = append(blobs, snapshotBlob{name: local, id: fields[2], size: size})
		ids.WriteString(fields[2] + "\n")
	}
	return blobs, ids.String(), nil
}

type boundedCommandBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (output *boundedCommandBuffer) Write(data []byte) (int, error) {
	if len(data) > output.limit-output.buffer.Len() {
		return 0, fmt.Errorf("command output exceeded the supported size")
	}
	return output.buffer.Write(data)
}

func boundedCommandOutput(cmd *exec.Cmd, limit int) ([]byte, error) {
	output := &boundedCommandBuffer{limit: limit}
	cmd.Stdout = output
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return output.buffer.Bytes(), nil
}

func unpackSnapshot(blobs []snapshotBlob, data []byte, destination string) (err error) {
	if err := os.MkdirAll(destination, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	for _, blob := range blobs {
		header, remaining, found := bytes.Cut(data, []byte("\n"))
		if !found || string(header) != fmt.Sprintf("%s blob %d", blob.id, blob.size) ||
			len(remaining) <= blob.size || remaining[blob.size] != '\n' {
			return fmt.Errorf("Git blob framing differs for %q", blob.name)
		}
		if err := writeSnapshotBlob(root, blob.name, remaining[:blob.size]); err != nil {
			return err
		}
		data = remaining[blob.size+1:]
	}
	if len(data) != 0 {
		return fmt.Errorf("unexpected trailing Git snapshot bytes")
	}
	return nil
}

func writeSnapshotBlob(root *os.Root, name string, data []byte) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	return errors.Join(writeErr, file.Close())
}
