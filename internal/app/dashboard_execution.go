package app

import (
	"context"
	"runtime"
	"sync"

	"github.com/ben-ranford/lopper/internal/analysis"
	"github.com/ben-ranford/lopper/internal/dashboard"
)

type dashboardAnalysisJob struct {
	index        int
	repoInput    dashboard.RepoInput
	analyseInput analysis.Request
}

type dashboardExecutionPlan struct {
	jobs           []dashboardAnalysisJob
	maxWorkers     int
	initialResults []dashboard.RepoAnalysis
}

type dashboardPreparedRepo struct {
	index           int
	input           dashboard.RepoInput
	remoteCacheRoot string
}

func (a *App) runDashboardAnalyses(ctx context.Context, request DashboardRequest, repos []dashboard.RepoInput) []dashboard.RepoAnalysis {
	return a.executeDashboardAnalysisPlan(ctx, planDashboardExecution(request, repos))
}

func planDashboardExecution(request DashboardRequest, repos []dashboard.RepoInput) dashboardExecutionPlan {
	prepared := make([]dashboardPreparedRepo, 0, len(repos))
	for index, repo := range repos {
		prepared = append(prepared, dashboardPreparedRepo{
			index: index,
			input: repo,
		})
	}
	return planPreparedDashboardExecution(request, prepared, initialDashboardResults(repos))
}

func planPreparedDashboardExecution(request DashboardRequest, repos []dashboardPreparedRepo, initialResults []dashboard.RepoAnalysis) dashboardExecutionPlan {
	topN := request.TopN
	if topN <= 0 {
		topN = 20
	}

	jobs := make([]dashboardAnalysisJob, 0, len(repos))
	for _, repo := range repos {
		repoInput := repo.input
		options := dashboardExecutionOptions(repoInput)
		if repo.remoteCacheRoot != "" {
			if options.cache == nil && request.Features.Enabled(DashboardAnalysisPolicyPreviewFeature) {
				options.cache = &analysis.CacheOptions{Enabled: true}
			}
			cache, err := resolveDashboardRemoteAnalysisCache(repoInput, repo.remoteCacheRoot, options.cache)
			if err != nil {
				initialResults[repo.index].Err = err
				continue
			}
			options.cache = cache
		} else {
			options.cache = resolveDashboardLocalAnalysisCache(repoInput.Path, options.cache)
		}
		jobs = append(jobs, dashboardAnalysisJob{
			index:     repo.index,
			repoInput: repoInput,
			analyseInput: options.applyTo(analysis.Request{
				RepoPath: repoInput.Path,
				TopN:     topN,
				Language: repoInput.Language,
				Features: request.Features,
			}),
		})
	}

	maxWorkers := runtime.NumCPU()
	if maxWorkers < 1 {
		maxWorkers = 1
	}
	if len(jobs) < maxWorkers {
		maxWorkers = len(jobs)
	}

	return dashboardExecutionPlan{
		jobs:           jobs,
		maxWorkers:     maxWorkers,
		initialResults: initialResults,
	}
}

func (a *App) executeDashboardAnalysisPlan(ctx context.Context, plan dashboardExecutionPlan) []dashboard.RepoAnalysis {
	results := append([]dashboard.RepoAnalysis{}, plan.initialResults...)
	if len(results) == 0 {
		results = make([]dashboard.RepoAnalysis, len(plan.jobs))
	}
	if len(plan.jobs) == 0 {
		return results
	}

	jobs := make(chan dashboardAnalysisJob)
	var waitGroup sync.WaitGroup

	for workerIndex := 0; workerIndex < plan.maxWorkers; workerIndex++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for job := range jobs {
				reportData, err := a.Analyzer.Analyse(ctx, job.analyseInput)
				results[job.index] = dashboard.RepoAnalysis{
					Input:  job.repoInput,
					Report: reportData,
					Err:    err,
				}
			}
		}()
	}

	for _, job := range plan.jobs {
		jobs <- job
	}
	close(jobs)

	waitGroup.Wait()
	return results
}

func initialDashboardResults(repos []dashboard.RepoInput) []dashboard.RepoAnalysis {
	results := make([]dashboard.RepoAnalysis, len(repos))
	for index, repo := range repos {
		results[index].Input = repo
	}
	return results
}
