package app

import (
	"strings"

	"github.com/ben-ranford/lopper/internal/analysis"
)

type analysisExecutionOptions struct {
	scopeMode      string
	runtimeProfile string
	runtimeTrace   string
	include        []string
	exclude        []string
	cache          *analysis.CacheOptions
}

func (ao *analysisExecutionOptions) applyTo(request analysis.Request) analysis.Request {
	request.ScopeMode = ao.scopeMode
	request.RuntimeProfile = ao.runtimeProfile
	request.RuntimeTracePath, request.RuntimeTracePathExplicit = normalizeRuntimeTraceOption(ao.runtimeTrace)
	request.IncludePatterns = ao.include
	request.ExcludePatterns = ao.exclude
	request.Cache = ao.cache
	return request
}

func normalizeRuntimeTraceOption(value string) (string, bool) {
	trace := strings.TrimSpace(value)
	return trace, trace != ""
}
