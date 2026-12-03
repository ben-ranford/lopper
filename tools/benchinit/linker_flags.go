package main

import (
	"fmt"
	"strings"
)

const linkerSpace = " \t\r\n"

// Linker assignments can replace a source initializer. A pattern qualifies
// the linked test binary, rather than the variable named in its arguments.
// Require disjoint assignments even when the build applies a package pattern.
func verifyLinkerAssignments(raw string, plan movePlan) error {
	targets, err := linkerAssignedSymbols(raw)
	if err != nil {
		return err
	}
	checked := make(map[string]bool)
	for _, pair := range plan.Initializers {
		checked[pair.Before.String()] = true
		checked[pair.After.String()] = true
	}
	for _, aliases := range [][]alias{plan.BaseAliases, plan.HeadAliases} {
		for _, item := range aliases {
			checked[item.Alias.String()] = true
		}
	}
	for _, target := range targets {
		if checked[target] {
			return fmt.Errorf("linker -X targets reviewed initializer %s", target)
		}
	}
	return nil
}

func linkerAssignedSymbols(raw string) ([]string, error) {
	flags, err := linkerFlagList(raw)
	if err != nil {
		return nil, err
	}
	var targets []string
	for len(flags) > 0 {
		token := flags[0]
		flags = flags[1:]
		name, argument, assigned := strings.Cut(token, "=")
		if name != "-X" && name != "--X" {
			continue
		}
		if !assigned && len(flags) > 0 {
			argument, flags = flags[0], flags[1:]
		}
		target, _, value := strings.Cut(argument, "=")
		dot := strings.LastIndexByte(target, '.')
		if !value || dot <= 0 || dot == len(target)-1 {
			return nil, fmt.Errorf("linker -X requires importpath.name=value")
		}
		targets = append(targets, target)
	}
	return targets, nil
}

// The Go build command accepts [pattern=]args for -ldflags. It recognizes
// whole-field quotes and keeps the quoted contents unchanged.
func linkerFlagList(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && raw[0] != '-' {
		pattern, rest, found := strings.Cut(raw, "=")
		if !found || strings.TrimSpace(pattern) == "" || raw[0] == '\'' || raw[0] == '"' {
			return nil, fmt.Errorf("invalid Go linker package pattern")
		}
		raw = rest
	}
	var args []string
	for raw = strings.TrimLeft(raw, linkerSpace); raw != ""; raw = strings.TrimLeft(raw, linkerSpace) {
		if raw[0] == '\'' || raw[0] == '"' {
			end := strings.IndexByte(raw[1:], raw[0])
			if end < 0 {
				return nil, fmt.Errorf("unclosed Go linker flag quote")
			}
			args, raw = append(args, raw[1:end+1]), raw[end+2:]
			continue
		}
		end := strings.IndexAny(raw, linkerSpace)
		if end < 0 {
			return append(args, raw), nil
		}
		args, raw = append(args, raw[:end]), raw[end:]
	}
	return args, nil
}
