package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/dashboard"
	"github.com/ben-ranford/lopper/internal/notify"
	"github.com/ben-ranford/lopper/internal/report"
)

func TestDashboardNotificationSummaryUsesSuccessfulAnalyses(t *testing.T) {
	analyses := []dashboard.RepoAnalysis{
		{Report: report.Report{Summary: &report.Summary{DependencyCount: 2, UsedExportsCount: 1, TotalExportsCount: 2}}},
		{Report: report.Report{Dependencies: []report.DependencyReport{{UsedExportsCount: 2, TotalExportsCount: 4}}}},
		{
			Report: report.Report{Summary: &report.Summary{DependencyCount: 99}},
			Err:    errors.New("repository inaccessible"),
		},
	}
	summary := dashboardNotificationSummary(analyses)
	if summary.DependencyCount != 3 || summary.UsedExportsCount != 3 || summary.TotalExportsCount != 6 || summary.UsedPercent != 50 {
		t.Fatalf("aggregate notification summary = %#v", summary)
	}
}

func TestDashboardDirectionalNotificationsCompareMatchedSuccessfulRepositories(t *testing.T) {
	t.Setenv(notify.EnvOn, "")
	t.Setenv(notify.EnvSlackWebhook, "")
	t.Setenv(notify.EnvTeamsWebhook, "")

	tests := []struct {
		name         string
		baseline     []dashboard.RepoAnalysis
		current      []dashboard.RepoAnalysis
		trigger      notify.Trigger
		wantDelivery bool
		wantDelta    float64
	}{
		{
			name:         "regression despite unrelated repository failure",
			baseline:     []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 0), dashboardNotificationRepo("worker", 1, 1)},
			current:      []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 1), failedDashboardNotificationRepo("worker")},
			trigger:      notify.TriggerRegression,
			wantDelivery: true,
			wantDelta:    100,
		},
		{
			name:         "improvement with same repository",
			baseline:     []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 2, 2)},
			current:      []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 2, 1)},
			trigger:      notify.TriggerImprovement,
			wantDelivery: true,
			wantDelta:    -50,
		},
		{
			name:     "added repository does not regress",
			baseline: []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 0)},
			current:  []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 0), dashboardNotificationRepo("worker", 1, 1)},
			trigger:  notify.TriggerRegression,
		},
		{
			name:     "removed repository does not improve",
			baseline: []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 0), dashboardNotificationRepo("worker", 1, 1)},
			current:  []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 0)},
			trigger:  notify.TriggerImprovement,
		},
		{
			name:     "recovered baseline failure does not improve",
			baseline: []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 1), failedDashboardNotificationRepo("worker")},
			current:  []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 1), dashboardNotificationRepo("worker", 1, 0)},
			trigger:  notify.TriggerImprovement,
		},
		{
			name:     "repository replacement does not regress",
			baseline: []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 0)},
			current:  []dashboard.RepoAnalysis{dashboardNotificationRepo("worker", 1, 1)},
			trigger:  notify.TriggerRegression,
		},
		{
			name:     "no baseline dependencies in matched repositories",
			baseline: []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 0, 0), dashboardNotificationRepo("worker", 1, 0)},
			current:  []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 1)},
			trigger:  notify.TriggerRegression,
		},
		{
			name:     "no current dependencies in matched repositories",
			baseline: []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 1, 1)},
			current:  []dashboard.RepoAnalysis{dashboardNotificationRepo("api", 0, 0), dashboardNotificationRepo("worker", 1, 0)},
			trigger:  notify.TriggerImprovement,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := t.TempDir()
			baseline := dashboard.Aggregate(testTime(), test.baseline)
			const baselineKey = "label:baseline"
			if _, err := dashboard.SaveSnapshot(store, baselineKey, baseline, testTime()); err != nil {
				t.Fatal(err)
			}

			analyzer := &mapAnalyzer{reports: map[string]report.Report{}, errs: map[string]error{}}
			request := DefaultRequest()
			request.Mode = ModeDashboard
			request.Dashboard.Features = mustResolveAppTestFeatures(t, DashboardAnalysisPolicyPreviewFeature)
			request.Dashboard.BaselineStorePath = store
			request.Dashboard.BaselineKey = baselineKey
			for _, result := range test.current {
				request.Dashboard.Repos = append(request.Dashboard.Repos, DashboardRepo{Name: result.Input.Name, Path: result.Input.Path})
				analyzer.reports[result.Input.Path] = result.Report
				if result.Err != nil {
					analyzer.errs[result.Input.Path] = result.Err
				}
			}
			target := "https://fixture.invalid/notification"
			request.Dashboard.NotificationFlags = &notify.Overrides{SlackWebhookURL: &target, GlobalTrigger: &test.trigger}

			sender := &fakeNotifier{}
			application := &App{Analyzer: analyzer, Notify: notify.NewDispatcher(map[notify.Channel]notify.Notifier{notify.ChannelSlack: sender})}
			if _, err := application.Execute(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			assertDirectionalDashboardNotification(t, sender, test.wantDelivery, test.wantDelta)
		})
	}
}

func assertDirectionalDashboardNotification(t *testing.T, sender *fakeNotifier, wantDelivery bool, wantDelta float64) {
	t.Helper()
	if sender.called != wantDelivery {
		t.Fatalf("delivery = %v, want %v", sender.called, wantDelivery)
	}
	if !sender.called {
		return
	}
	got := sender.lastDelivery.Outcome.WasteIncreasePercent
	if got == nil || *got != wantDelta {
		t.Fatalf("delivery outcome = %#v, want waste change of %g percentage points", sender.lastDelivery.Outcome, wantDelta)
	}
}

func dashboardNotificationRepo(name string, dependencies, wasteCandidates int) dashboard.RepoAnalysis {
	result := dashboard.RepoAnalysis{
		Input:  dashboard.RepoInput{Name: name, Path: "./" + name},
		Report: report.Report{Dependencies: make([]report.DependencyReport, dependencies)},
	}
	for i := range wasteCandidates {
		result.Report.Dependencies[i].Recommendations = []report.Recommendation{{Code: "remove-unused-dependency"}}
	}
	return result
}

func failedDashboardNotificationRepo(name string) dashboard.RepoAnalysis {
	result := dashboardNotificationRepo(name, 0, 0)
	result.Err = errors.New("repository inaccessible")
	return result
}

func TestDashboardNotificationRequestRequiresCLIOptIn(t *testing.T) {
	t.Setenv(notify.EnvSlackWebhook, "https://env.invalid/fixture")
	trigger := "always"
	config, err := resolveDashboardNotifications(&dashboard.ConfigNotifications{On: &trigger}, nil)
	if err != nil || config.HasTargets() {
		t.Fatalf("programmatic request opted into notification: config=%#v error=%v", config, err)
	}
	config, err = resolveDashboardNotifications(&dashboard.ConfigNotifications{}, &notify.Overrides{})
	if err != nil || config.HasTargets() {
		t.Fatalf("empty dashboard notification settings opted in: config=%#v error=%v", config, err)
	}
}

func TestDashboardRejectsUnavailableNotificationPolicyBeforeAnalysis(t *testing.T) {
	t.Setenv(notify.EnvOn, "")
	t.Setenv(notify.EnvSlackWebhook, "")
	t.Setenv(notify.EnvTeamsWebhook, "")
	target := "https://fixture.invalid/notify"
	breach := notify.TriggerBreach
	analyzer := &fakeAnalyzer{}
	application := &App{Analyzer: analyzer}
	request := DefaultRequest()
	request.Mode = ModeDashboard
	request.Dashboard.Repos = []DashboardRepo{{Path: t.TempDir()}}
	request.Dashboard.NotificationFlags = &notify.Overrides{SlackWebhookURL: &target, GlobalTrigger: &breach}
	if _, err := application.Execute(t.Context(), request); err == nil || !strings.Contains(err.Error(), DashboardAnalysisPolicyPreviewFeature) {
		t.Fatalf("expected a preview requirement for notification flags, got %v", err)
	}

	request.Dashboard.Features = mustResolveAppTestFeatures(t, DashboardAnalysisPolicyPreviewFeature)
	if _, err := application.Execute(t.Context(), request); err == nil || !strings.Contains(err.Error(), "dashboard has no threshold gating") {
		t.Fatalf("expected dashboard to reject a breach notification, got %v", err)
	}
	if analyzer.called {
		t.Fatal("analysis ran with an invalid notification policy")
	}
}

func TestResolveDashboardNotificationTriggerPrecedence(t *testing.T) {
	t.Setenv(notify.EnvOn, "regression")
	t.Setenv(notify.EnvSlackWebhook, "https://env.invalid/slack")
	t.Setenv(notify.EnvTeamsWebhook, "https://env.invalid/teams")
	always := "always"
	improvement := "improvement"
	configRules := &dashboard.ConfigNotifications{
		On:    &always,
		Slack: dashboard.ConfigChannelRules{On: &always},
		Teams: dashboard.ConfigChannelRules{On: &improvement},
	}
	cli := notify.Overrides{}
	envConfig, err := resolveDashboardNotifications(configRules, &cli)
	if err != nil || envConfig.Slack.Trigger != notify.TriggerRegression || envConfig.Teams.Trigger != notify.TriggerRegression {
		t.Fatalf("environment did not override config: %#v, error=%v", envConfig, err)
	}

	cliTarget := "https://cli.invalid/slack"
	cliTrigger := notify.TriggerImprovement
	cli.GlobalTrigger = &cliTrigger
	cli.SlackWebhookURL = &cliTarget
	resolved, err := resolveDashboardNotifications(configRules, &cli)
	if err != nil || resolved.Slack.WebhookURL != cliTarget || resolved.Teams.WebhookURL != "https://env.invalid/teams" ||
		resolved.Slack.Trigger != notify.TriggerImprovement || resolved.Teams.Trigger != notify.TriggerImprovement {
		t.Fatalf("CLI did not override environment: %#v, error=%v", resolved, err)
	}

	t.Setenv(notify.EnvOn, "unexpected")
	if _, err := resolveDashboardNotifications(configRules, &cli); err == nil {
		t.Fatal("expected explicit dashboard notification to validate the environment")
	}
	invalid := "unexpected"
	configRules.Teams.On = &invalid
	if _, err := resolveDashboardNotifications(configRules, &cli); err == nil {
		t.Fatal("expected invalid dashboard config trigger to fail")
	}
}

func TestDashboardNotificationFailureBecomesReportWarning(t *testing.T) {
	t.Setenv(notify.EnvOn, "")
	t.Setenv(notify.EnvSlackWebhook, "")
	t.Setenv(notify.EnvTeamsWebhook, "")
	for _, format := range []string{"json", "csv"} {
		t.Run(format, func(t *testing.T) {
			testDashboardNotificationFailure(t, format)
		})
	}
}

func testDashboardNotificationFailure(t *testing.T, format string) {
	t.Helper()
	target := "https://fixture.invalid/private"
	sender := &fakeNotifier{err: errors.New("delivery unavailable")}
	application := &App{Analyzer: &fakeAnalyzer{}, Notify: notify.NewDispatcher(map[notify.Channel]notify.Notifier{notify.ChannelSlack: sender})}
	request := DefaultRequest()
	request.Mode = ModeDashboard
	request.Dashboard.Features = mustResolveAppTestFeatures(t, DashboardAnalysisPolicyPreviewFeature)
	request.Dashboard.Format = format
	request.Dashboard.Repos = []DashboardRepo{{Path: t.TempDir()}}
	request.Dashboard.NotificationFlags = &notify.Overrides{SlackWebhookURL: &target}
	var warnings []string
	request.Dashboard.Warn = func(warning string) { warnings = append(warnings, warning) }
	output, err := application.Execute(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !sender.called || sender.lastDelivery.Report.Summary == nil || sender.lastDelivery.Report.Summary.DependencyCount != 0 {
		t.Fatalf("expected a dashboard notice for the empty analysis, got %#v", sender.lastDelivery)
	}
	if format == "json" {
		assertContainsAll(t, output, []string{"notification delivery failed", "delivery unavailable"})
		if len(warnings) != 0 {
			t.Fatalf("JSON report also emitted stream warnings: %v", warnings)
		}
		return
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "delivery unavailable") {
		t.Fatalf("expected a delivery warning on the warning stream, got %v", warnings)
	}
}
