package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ben-ranford/lopper/internal/app"
	"github.com/ben-ranford/lopper/internal/version"
)

type Executor interface {
	Execute(ctx context.Context, req app.Request) (string, error)
}

type CommandLine struct {
	Executor      Executor
	Out           io.Writer
	Err           io.Writer
	VersionOutput string
}

func New(executor Executor, out, errOut io.Writer) *CommandLine {
	return &CommandLine{
		Executor:      executor,
		Out:           out,
		Err:           errOut,
		VersionOutput: version.String(),
	}
}

func (c *CommandLine) Run(ctx context.Context, args []string) int {
	req, err := ParseArgs(args)
	if err != nil {
		return c.handleParseError(err)
	}
	if err := c.writeFeatureDeprecationWarnings(req); err != nil {
		return 1
	}

	var warnings []string
	if req.Mode == app.ModeDashboard {
		req.Dashboard.Warn = func(warning string) {
			warnings = append(warnings, warning)
		}
	}
	output, runErr := c.Executor.Execute(ctx, req)
	warningErr := c.writeWarnings(warnings)
	writeErr := c.writeOutput(output)
	if writeErr != nil || warningErr != nil {
		if runErr != nil {
			return exitCodeForRunError(runErr)
		}
		return 1
	}

	if runErr != nil {
		writeErr = c.writeErrln(runErr.Error())
		if writeErr != nil {
			return 1
		}
		return exitCodeForRunError(runErr)
	}

	return 0
}

func (c *CommandLine) writeFeatureDeprecationWarnings(req app.Request) error {
	return c.writeWarnings(featureDeprecationWarnings(req))
}

func (c *CommandLine) writeWarnings(warnings []string) error {
	for _, warning := range warnings {
		if err := c.writeErrln("warning: " + warning); err != nil {
			return err
		}
	}
	return nil
}

func featureDeprecationWarnings(req app.Request) []string {
	switch req.Mode {
	case app.ModeAnalyse:
		return req.Analyse.Features.DeprecationWarnings()
	case app.ModeDashboard:
		return req.Dashboard.Features.DeprecationWarnings()
	case app.ModeBaseline:
		return req.Baseline.Features.DeprecationWarnings()
	case app.ModePRReview:
		return req.PRReview.Features.DeprecationWarnings()
	case app.ModeProfile:
		return req.Profile.Features.DeprecationWarnings()
	case app.ModeMCP:
		return req.MCP.Features.DeprecationWarnings()
	case app.ModeAdvisory:
		return req.Advisory.Features.DeprecationWarnings()
	case app.ModeTUI:
		return req.TUI.Features.DeprecationWarnings()
	default:
		return nil
	}
}

func (c *CommandLine) handleParseError(parseErr error) int {
	if errors.Is(parseErr, ErrVersionRequested) {
		if c.writeOutln(c.VersionOutput) != nil {
			return 1
		}
		return 0
	}
	if errors.Is(parseErr, ErrHelpRequested) {
		if c.writeOut(Usage()) != nil {
			return 1
		}
		return 0
	}
	if c.writeErrf("error: %v\n\n", parseErr) != nil {
		return 1
	}
	if c.writeErr(Usage()) != nil {
		return 1
	}
	return 2
}

func (c *CommandLine) writeOutput(output string) error {
	if output == "" {
		return nil
	}
	err := c.writeOut(output)
	if err != nil {
		return err
	}
	if strings.HasSuffix(output, "\n") {
		return nil
	}
	err = c.writeOutln()
	if err != nil {
		return err
	}
	return nil
}

func exitCodeForRunError(runErr error) int {
	if errors.Is(runErr, app.ErrFailOnIncrease) ||
		errors.Is(runErr, app.ErrUncertaintyThresholdExceeded) ||
		errors.Is(runErr, app.ErrDeniedLicenses) ||
		errors.Is(runErr, app.ErrReachableVulnerabilities) ||
		errors.Is(runErr, app.ErrPRReviewRegressions) {
		return 3
	}
	if errors.Is(runErr, app.ErrLockfileDrift) {
		return 4
	}
	return 1
}

func (c *CommandLine) writeOut(value string) error {
	_, err := fmt.Fprint(c.Out, value)
	return err
}

func (c *CommandLine) writeErr(value string) error {
	_, err := fmt.Fprint(c.Err, value)
	return err
}

func (c *CommandLine) writeErrf(format string, args ...any) error {
	_, err := fmt.Fprintf(c.Err, format, args...)
	return err
}

func (c *CommandLine) writeErrln(args ...any) error {
	_, err := fmt.Fprintln(c.Err, args...)
	return err
}

func (c *CommandLine) writeOutln(args ...any) error {
	_, err := fmt.Fprintln(c.Out, args...)
	return err
}
